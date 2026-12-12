package backup

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/profile"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

type member struct {
	file                       *zip.File
	rel                        string
	external, skipped, invalid bool
}
type historyLoss struct {
	rel, kind     string
	before, after [2]int64
}
type transfer struct {
	Options
	source             string
	members            []member
	restored, external int
	kept, warnings     []string
	losses             []historyLoss
	policy             *hostPolicy
}

func normalize(name string) (string, bool) {
	name = strings.ReplaceAll(name, "\\", "/")
	if strings.ContainsAny(name, ":\x00") || strings.HasPrefix(name, "/") {
		return "", false
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return "", false
		}
	}
	rel := path.Clean(name)
	return rel, fs.ValidPath(rel) && rel != "."
}

func importSkip(rel string) bool {
	parts := strings.Split(rel, "/")
	return in(parts[len(parts)-1], "gateway_state.json gateway.pid cron.pid gateway.lock processes.json .backup.lock") || in(parts[0], "lost+found portal-recovery") || in(profileParts(parts)[0], "cache installs tools") || journal(rel)
}

func (t *transfer) classify(files []*zip.File) (string, error) {
	if len(files) == 0 {
		return "", errors.New("zip archive is empty")
	}
	found := false
	dirs := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		if in(path.Base(f.Name), "config.yaml .env state.db") {
			found = true
		}
		if dir, _, ok := strings.Cut(f.Name, "/"); ok {
			dirs[dir] = true
		}
	}
	if !found {
		return "", errors.New("zip does not appear to be a Hermes backup (no config.yaml, .env, or state databases found)")
	}
	prefix := ""
	if len(dirs) == 1 {
		for dir := range dirs {
			if in(dir, ".hermes hermes") {
				prefix = dir + "/"
			}
		}
	}
	for _, f := range files {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		m := member{file: f}
		name := strings.TrimPrefix(f.Name, prefix)
		if strings.HasPrefix(f.Name, "_external/") {
			m.external = true
			name = strings.TrimPrefix(f.Name, "_external/")
		}
		rel, ok := normalize(name)
		if !ok || !f.Mode().IsRegular() {
			m.invalid = true
			m.rel = name
		} else {
			m.rel = rel
			m.skipped = !m.external && importSkip(rel)
			if m.external && (in(path.Base(rel), "gateway.lock .backup.lock") || journal(rel)) {
				m.invalid = true
			}
		}
		t.members = append(t.members, m)
	}
	return prefix, nil
}

func (t *transfer) damaged() []string {
	var problems []string
	for _, m := range t.members {
		if m.skipped {
			continue
		}
		r, e := m.file.Open()
		if e == nil {
			_, e = io.Copy(io.Discard, r)
			r.Close()
		}
		if e != nil {
			reason := e.Error()
			if errors.Is(e, zip.ErrChecksum) {
				reason = fmt.Sprintf("Bad CRC-32 for '%s'", m.file.Name)
			}
			problems = append(problems, m.file.Name+": "+reason)
		}
	}
	return problems
}

func exists(file string) bool { _, e := os.Lstat(file); return e == nil }

func (t *transfer) confirm() (bool, int) {
	if t.Force || (!exists(filepath.Join(t.Home, "config.yaml")) && !exists(filepath.Join(t.Home, ".env"))) {
		return true, 0
	}
	fmt.Fprint(t.Out, "\nWarning: Target directory already has Hermes configuration.\nImporting will overwrite existing files with backup contents.\n\nContinue? [y/N] ")
	var ans string
	if t.In != nil {
		ans, _ = bufio.NewReader(t.In).ReadString('\n')
	}
	if ans == "" {
		fmt.Fprintln(t.Out, "\nAborted.")
		return false, 1
	}
	ans = strings.TrimSpace(strings.ToLower(ans))
	if ans != "yes" && ans != "y" {
		fmt.Fprintln(t.Out, "Aborted.")
		return false, 0
	}
	return true, 0
}

func (t *transfer) reserve() (func(), error) {
	homes := map[string]bool{t.Home: true}
	for _, m := range t.members {
		if m.external || m.invalid {
			continue
		}
		p, err := safePath(t.Home, m.rel)
		if err != nil {
			continue
		}
		parts := strings.Split(m.rel, "/")
		if len(parts) >= 3 && parts[0] == "profiles" {
			homes[filepath.Join(t.Home, parts[0], parts[1])] = true
		}
		if strings.HasSuffix(p, ".db") {
			homes[filepath.Dir(p)] = true
		}
	}
	if t.policy != nil {
		for _, name := range t.policy.created {
			homes[filepath.Join(t.Home, "profiles", name)] = true
		}
	}
	dirs := sortedKeys(homes)
	var locks []*os.File
	release := func() {
		for _, l := range locks {
			_ = l.Close()
		}
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0700); err != nil {
			release()
			return nil, err
		}
		l, err := exclusive(filepath.Join(dir, "gateway.lock"), 0)
		if err != nil {
			release()
			return nil, fmt.Errorf("Exclusive maintenance refused: Gateway runtime already owns profile %s. Drain and stop the gateway, then retry.", dir)
		}
		locks = append(locks, l)
	}
	return release, nil
}

func privateName() string {
	var b [12]byte
	rand.Read(b[:])
	return fmt.Sprintf(".hermes-import-%x", b)
}

// publish writes through a directory descriptor. No partial bytes, credentials,
// or newly-restored database pages become visible at the final path.
func (t *transfer) publish(root, rel string, external bool, src io.Reader) error {
	target, err := safePath(root, rel)
	if err != nil {
		return err
	}
	if target == t.source {
		return errors.New("refusing to replace the source archive")
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer r.Close()
	dir := filepath.Dir(rel)
	if err = r.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if _, err = safePath(root, rel); err != nil {
		return err
	}
	db := strings.HasSuffix(rel, ".db")
	secret := db || in(path.Base(rel), ".env auth.json vault.key vault.json.enc config.yaml") || external && hasSuffix(rel, ".env", ".json", ".conf")
	mode := os.FileMode(0666)
	var existing os.FileMode
	if st, e := r.Lstat(rel); e == nil {
		if !st.Mode().IsRegular() {
			return errors.New("path traversal blocked")
		}
		existing = st.Mode().Perm()
		mode = 0600
	} else if !os.IsNotExist(e) {
		return e
	}
	if secret {
		mode = 0600
	}
	tmp := filepath.Join(dir, privateName())
	f, err := r.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer r.Remove(tmp)
	if db {
		for _, suffix := range []string{"-shm", "-wal", "-journal"} {
			defer r.Remove(tmp + suffix)
		}
	}
	if _, err = io.Copy(f, src); err == nil && existing != 0 && !secret {
		err = f.Chmod(existing)
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if _, err = safePath(root, rel); err != nil {
		return err
	}
	if db {
		staged := filepath.Join(root, tmp)
		kind, a, b := store.BackupRowCounts(target)
		next, c, d := store.BackupRowCounts(staged)
		if err = store.RestoreDatabase(staged, target); err != nil {
			return err
		}
		if kind == next && (kind == "sessions" && d < b || kind == "tasks" && (a > c || b > d)) {
			t.losses = append(t.losses, historyLoss{rel, kind, [2]int64{a, b}, [2]int64{c, d}})
		}
		if err = r.Chmod(rel, 0600); err != nil {
			return err
		}
	} else if err = r.Rename(tmp, rel); err != nil {
		return err
	}
	return syncDir(filepath.Dir(target))
}

func (t *transfer) extract(m member) error {
	if m.invalid {
		return errors.New("path traversal blocked")
	}
	root := t.Home
	if m.external {
		root = t.UserHome
	}
	src, err := m.file.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	if !m.external && t.policy != nil && t.policy.needsMerge(m.rel) {
		data, err := io.ReadAll(src)
		if err != nil {
			return err
		}
		data, err = t.policy.merge(m.rel, data)
		if err != nil {
			return err
		}
		return t.publish(root, m.rel, false, bytes.NewReader(data))
	}
	return t.publish(root, m.rel, m.external, src)
}

func (t *transfer) restore() error {
	if t.MessagingOff && !t.KeepHost {
		return errors.New("--messaging-off needs --keep-host")
	}
	if t.KeepHost {
		policy, err := t.newPolicy()
		if err != nil {
			return err
		}
		t.policy = policy
	}
	release, err := t.reserve()
	if err != nil {
		return err
	}
	defer release()
	if t.policy != nil {
		if err = t.policy.begin(); err != nil {
			return err
		}
	}
	for _, m := range t.members {
		if m.skipped || t.policy != nil && !m.external && t.policy.skip(m.rel) {
			t.kept = append(t.kept, m.rel)
			continue
		}
		if err = t.extract(m); err != nil {
			rel := m.rel
			if m.external {
				rel = m.file.Name
			}
			t.warnings = append(t.warnings, fmt.Sprintf("  %s: %v", rel, err))
			continue
		}
		t.restored++
		if m.external {
			t.external++
		}
		if t.restored%500 == 0 {
			fmt.Fprintf(t.Out, "  %d/%d files ...\n", t.restored, len(t.members))
		}
	}
	if t.policy != nil {
		t.policy.finish()
	}
	return nil
}

func (t *transfer) reportLosses() {
	for _, kind := range []string{"sessions", "tasks"} {
		shown := false
		title, a, b := "Session data", "session(s)", "message(s)"
		if kind == "tasks" {
			title, a, b = "Kanban board data", "task(s)", "event(s)"
		}
		for _, loss := range t.losses {
			if loss.kind != kind {
				continue
			}
			if !shown {
				fmt.Fprintf(t.Out, "\n  ⚠ %s replaced by older backup contents:\n", title)
				shown = true
			}
			fmt.Fprintf(t.Out, "    %s: %d %s / %d %s -> %d / %d\n", loss.rel, loss.before[0], a, loss.before[1], b, loss.after[0], loss.after[1])
		}
		if shown {
			fmt.Fprintln(t.Out, "    Anything recorded after the backup was taken is not in it.", recoveryHint)
		}
	}
}

func (t *transfer) report(elapsed time.Duration) int {
	out := t.Out
	status := "complete"
	if len(t.warnings) > 0 {
		status = "incomplete"
	}
	fmt.Fprintf(out, "\nImport %s: %d files restored in %.1fs\n  Target: %s\n", status, t.restored, elapsed.Seconds(), t.Display)
	if t.external > 0 {
		fmt.Fprintf(out, "\n  Restored %d memory-provider file(s) to their original location(s) outside %s.\n", t.external, t.Display)
	}
	if len(t.warnings) > 0 {
		fmt.Fprintf(out, "\n  Warnings (%d files skipped):\n", len(t.warnings))
		capped(out, t.warnings, "")
	}
	t.reportLosses()
	if len(t.kept) > 0 {
		fmt.Fprintf(out, "\n  Preserved %d runtime state file(s) (kept this machine's, not the backup's):\n", len(t.kept))
		sort.Strings(t.kept)
		capped(out, t.kept, "    ")
	}
	names := profile.RestoreAliases(t.Home, out)
	fmt.Fprintln(out)
	if st, err := os.Stat(filepath.Join(t.Home, "hermes-agent")); err != nil || !st.IsDir() {
		fmt.Fprintln(out, "Note: The hermes-agent codebase was not included in the backup.\n  If this is a fresh install, run: hermes update")
	}
	if len(names) > 0 {
		fmt.Fprintln(out, "\nTo re-enable gateway services for profiles:")
		for _, name := range names {
			fmt.Fprintf(out, "  hermes -p %s gateway install\n", name)
		}
	}
	native := filepath.Join(t.UserHome, ".hermes"+os.Getenv("HERMES_DATA_DIR_SUFFIX"))
	if filepath.Clean(native) != filepath.Clean(t.Home) && (exists(filepath.Join(native, "config.yaml")) || exists(filepath.Join(native, ".env")) || exists(filepath.Join(native, "state.db"))) {
		fmt.Fprintf(out, "\nRestored into a non-default home; leaving the gateway service alone to avoid clashing with the install at %s.\nTo start a gateway for this home, run:  hermes gateway run\n", native)
	} else {
		fmt.Fprintln(out, "\nStart the gateway to activate cron jobs and messaging:\n  hermes gateway run")
	}
	if len(t.warnings) > 0 {
		fmt.Fprintf(out, "Import incomplete: %d file(s) were not restored (see Warnings above). Fix the cause and re-run the import.\n", len(t.warnings))
		return 1
	}
	fmt.Fprintln(out, "Done. Your Hermes configuration has been restored.")
	return 0
}

func (o Options) Import(filename string) int {
	src, err := filepath.Abs(filename)
	if err == nil {
		if p, e := filepath.EvalSymlinks(src); e == nil {
			src = p
		}
	}
	st, e := os.Stat(src)
	if err != nil || e != nil || !st.Mode().IsRegular() {
		fmt.Fprintf(o.Out, "Error: File not found: %s\n", src)
		return 1
	}
	z, err := zip.OpenReader(src)
	if err != nil && (!errors.Is(err, zip.ErrInsecurePath) || z == nil) {
		fmt.Fprintf(o.Out, "Error: Not a valid zip file: %s\n", src)
		return 1
	}
	defer z.Close()
	t := &transfer{Options: o, source: src}
	prefix, err := t.classify(z.File)
	if err != nil {
		fmt.Fprintln(o.Out, "Error:", err)
		return 1
	}
	fmt.Fprintf(o.Out, "Backup contains %d files\nTarget: %s\n", len(t.members), o.Display)
	if prefix != "" {
		fmt.Fprintf(o.Out, "Detected archive prefix: '%s' (will be stripped)\n", prefix)
	}
	if ok, code := t.confirm(); !ok {
		return code
	}
	fmt.Fprintln(o.Out, "\nChecking archive integrity ...")
	if broken := t.damaged(); len(broken) > 0 {
		fmt.Fprintf(o.Out, "Error: backup archive is damaged (%d member(s) fail to decompress or fail their CRC); nothing was restored:\n", len(broken))
		capped(o.Out, broken, "  ")
		return 1
	}
	fmt.Fprintf(o.Out, "\nImporting %d files ...\n", len(t.members))
	if err = os.MkdirAll(o.Home, 0700); err != nil {
		fmt.Fprintln(o.Out, "Error:", err)
		return 1
	}
	started := time.Now()
	if err = t.restore(); err != nil {
		fmt.Fprintln(o.Out, "\nImport refused; no files restored:", err)
		return 1
	}
	return t.report(time.Since(started))
}
