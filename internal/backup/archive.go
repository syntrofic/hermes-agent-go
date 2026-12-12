package backup

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

type Options struct {
	Home, Display, UserHome, Output, Label string
	Keep                                   int
	Force, KeepHost, MessagingOff          bool
	ExternalPaths                          []string
	In                                     io.Reader
	Out                                    io.Writer
}

const fullPrefix = "hermes-backup-"
const recoveryHint = "To restore a newer snapshot, start `hermes` in a terminal and run `/backup snapshot list`, then `/backup snapshot restore <id>` (CLI only)."

type entry struct {
	source, rel string
}

func exclusive(path string, wait time.Duration) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, errors.New("invalid lock file")
	}
	deadline := time.Now().Add(wait)
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !time.Now().Before(deadline) || !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, err
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func backupLock(home string) (*os.File, error) {
	return exclusive(filepath.Join(home, ".backup.lock"), 250*time.Millisecond)
}

func printLockError(out io.Writer, err error) int {
	if errors.Is(err, syscall.EWOULDBLOCK) {
		fmt.Fprintln(out, "Error: another Hermes backup is already running")
		return 2
	}
	fmt.Fprintln(out, "Error:", err)
	return 1
}

func in(s, names string) bool { return slices.Contains(strings.Fields(names), s) }
func hasSuffix(s string, values ...string) bool {
	for _, v := range values {
		if strings.HasSuffix(s, v) {
			return true
		}
	}
	return false
}
func journal(name string) bool { return hasSuffix(name, ".db-wal", ".db-shm", ".db-journal") }
func profileParts(parts []string) []string {
	if len(parts) >= 3 && parts[0] == "profiles" {
		return parts[2:]
	}
	return parts
}
func runtimeTree(rel string) bool {
	parts := strings.Split(rel, "/")
	p := profileParts(parts)
	if in(parts[0], "lost+found portal-recovery") || in(p[0], "installs models node runtimes tools browser_profiles bws_cache.enc.json bws_cache.json op_cache.json photon-sidecar.json") {
		return true
	}
	if len(p) >= 2 && (p[0] == "runtime" && p[1] == "provider-plugins" || p[0] == "cache" && !in(p[1], "audio citations documents generated images screenshots videos")) {
		return true
	}
	return in(strings.Join(p, "/"), "whatsapp/bridge.log whatsapp/bridge.log.1 platforms/whatsapp/bridge.log platforms/whatsapp/bridge.log.1")
}
func excludedDir(name string) bool {
	return in(name, "__pycache__ .git node_modules backups state-snapshots checkpoints browser-profiles browser-profile .venv venv site-packages .cache .tox .nox .pytest_cache .mypy_cache .ruff_cache")
}
func excludedFile(name string) bool {
	return journal(name) || hasSuffix(name, ".pyc", ".pyo") || in(name, ".backup.lock gateway.pid cron.pid") || strings.HasPrefix(name, "state.db.pre-update-emergency-") || strings.HasPrefix(name, "state.db.replaced-") || strings.HasPrefix(name, "state.db.retired-wal-")
}

func collect(home, outPath string) (files []entry, skipped []string, err error) {
	root, err := filepath.EvalSymlinks(home)
	if err != nil {
		return
	}
	dst := outPath
	if p, e := filepath.EvalSymlinks(outPath); e == nil {
		dst = p
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if path == root {
			return nil
		}
		rel, e := filepath.Rel(root, path)
		if e != nil {
			return e
		}
		rel = filepath.ToSlash(rel)
		name := d.Name()
		if runtimeTree(rel) || excludedDir(name) || rel == "hermes-agent" || strings.HasPrefix(name, "state.db.retired-wal-") {
			if d.IsDir() {
				skipped = append(skipped, rel)
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if excludedFile(name) || path == dst || !d.Type().IsRegular() {
			return nil
		}
		files = append(files, entry{path, rel})
		return nil
	})
	sort.Strings(skipped)
	return
}

func (o Options) external() ([]entry, []string) {
	var files []entry
	var skipped []string
	seen := map[string]bool{}
	home, e := filepath.EvalSymlinks(o.UserHome)
	if e != nil {
		return nil, nil
	}
	for _, path := range o.ExternalPaths {
		if strings.HasPrefix(path, "~/") {
			path = filepath.Join(home, path[2:])
		}
		real, e := filepath.EvalSymlinks(path)
		if e != nil {
			continue
		}
		if real == home || !underDir(home, real) {
			skipped = append(skipped, path)
			continue
		}
		st, e := os.Lstat(path)
		if e != nil || st.Mode()&os.ModeSymlink != 0 {
			continue
		}
		_ = filepath.WalkDir(real, func(p string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if d.IsDir() {
				if excludedDir(d.Name()) || d.Name() == "hermes-agent" {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || excludedFile(d.Name()) || seen[p] {
				return nil
			}
			rel, e := filepath.Rel(home, p)
			if e != nil {
				return e
			}
			files = append(files, entry{p, "_external/" + filepath.ToSlash(rel)})
			seen[p] = true
			return nil
		})
	}
	sort.Strings(skipped)
	return files, skipped
}

func openRegular(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, errors.New("not a regular file")
	}
	return f, nil
}

func (x entry) add(z *zip.Writer, scratch string) (int64, error) {
	path := x.source
	if strings.HasSuffix(path, ".db") {
		temp, err := os.MkdirTemp(scratch, ".sqlite-*")
		if err != nil {
			return 0, err
		}
		defer os.RemoveAll(temp)
		path = filepath.Join(temp, "snapshot.db")
		if err = store.SnapshotDatabase(x.source, path); err != nil {
			return 0, errors.New("SQLite safe copy failed")
		}
	}
	f, err := openRegular(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return 0, err
	}
	h, err := zip.FileInfoHeader(st)
	if err != nil {
		return 0, err
	}
	h.Name = x.rel
	h.Method = zip.Deflate
	w, err := z.CreateHeader(h)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(w, f)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", errMemberWrite, err)
	}
	return n, nil
}

var errMemberWrite = errors.New("failed to write archive member")

func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// Critical automatic backups never replace an earlier archive on a partial copy.
func writeArchive(dest string, files []entry, progress io.Writer, critical bool) (int64, []string, error) {
	dir := filepath.Dir(dest)
	if st, err := os.Lstat(dest); err == nil && !st.Mode().IsRegular() {
		return 0, nil, errors.New("refusing a linked or non-regular destination")
	}
	f, err := os.CreateTemp(dir, ".hermes-backup-*")
	if err != nil {
		return 0, nil, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	z := zip.NewWriter(f)
	var total int64
	var warnings []string
	for i, x := range files {
		n, err := x.add(z, dir)
		if err != nil {
			if critical || errors.Is(err, errMemberWrite) {
				return 0, nil, fmt.Errorf("%s: %w", x.rel, err)
			}
			warnings = append(warnings, x.rel+": "+err.Error())
			continue
		}
		total += n
		if progress != nil && (i+1)%500 == 0 {
			fmt.Fprintf(progress, "  %d/%d files ...\n", i+1, len(files))
		}
	}
	if err = z.Close(); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(f.Name(), dest)
	}
	if err == nil {
		err = syncDir(dir)
	}
	return total, warnings, err
}

func pruneZip(dir, prefix, pin string, keep int) int {
	if keep <= 0 {
		return 0
	}
	ents, _ := os.ReadDir(dir)
	count, deleted := 0, 0
	if pin != "" {
		count++
	}
	for i := len(ents) - 1; i >= 0; i-- {
		d := ents[i]
		n := d.Name()
		if n == pin || !d.Type().IsRegular() || !strings.HasPrefix(n, prefix) || !strings.HasSuffix(n, ".zip") || strings.HasSuffix(n, ".incomplete.zip") {
			continue
		}
		count++
		if count > keep && os.Remove(filepath.Join(dir, n)) == nil {
			deleted++
		}
	}
	return deleted
}

func sizeString(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%d B", size)
	}
	n := float64(size)
	for _, unit := range []string{"KB", "MB", "GB", "TB"} {
		n /= 1024
		if n < 1024 || unit == "TB" {
			return fmt.Sprintf("%.1f %s", n, unit)
		}
	}
	return ""
}

func capped(out io.Writer, lines []string, indent string) {
	for _, line := range lines[:min(10, len(lines))] {
		fmt.Fprintln(out, indent+line)
	}
	if len(lines) > 10 {
		fmt.Fprintf(out, "%s... and %d more\n", indent, len(lines)-10)
	}
}

func (o Options) destination() (string, error) {
	path := o.Output
	if path == "" {
		path = o.UserHome
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if st, e := os.Stat(path); e == nil && st.IsDir() {
		path = filepath.Join(path, fullPrefix+time.Now().Format("2006-01-02-150405")+".zip")
	}
	if !strings.EqualFold(filepath.Ext(path), ".zip") {
		path += ".zip"
	}
	return path, os.MkdirAll(filepath.Dir(path), 0700)
}

func (o Options) Full() int {
	out := o.Out
	if st, err := os.Stat(o.Home); err != nil || !st.IsDir() {
		fmt.Fprintf(out, "Error: Hermes home directory not found at %s\n", o.Home)
		return 1
	}
	lock, err := backupLock(o.Home)
	if err != nil {
		return printLockError(out, err)
	}
	defer lock.Close()
	path, err := o.destination()
	if err != nil {
		fmt.Fprintf(out, "Error: cannot write backup to %s: %v\n", o.Output, err)
		return 1
	}
	fmt.Fprintf(out, "Scanning %s ...\n", o.Display)
	files, skipped, err := collect(o.Home, path)
	if err != nil {
		fmt.Fprintln(out, "Error:", err)
		return 1
	}
	extra, outside := o.external()
	files = append(files, extra...)
	if len(files) == 0 {
		fmt.Fprintln(out, "No files to back up.")
		return 0
	}
	fmt.Fprintf(out, "Backing up %d files ...\n", len(files))
	started := time.Now()
	total, warnings, err := writeArchive(path, files, out, false)
	if err != nil {
		fmt.Fprintf(out, "Error: cannot write backup to %s: %v\n", path, err)
		return 1
	}
	st, err := os.Stat(path)
	if err != nil {
		fmt.Fprintln(out, "Error:", err)
		return 1
	}
	status := "complete"
	if len(warnings) > 0 {
		status = "incomplete"
	}
	fmt.Fprintf(out, "\nBackup %s: %s\n  Files:       %d\n  Original:    %s\n  Compressed:  %s\n  Time:        %.1fs\n", status, path, len(files), sizeString(total), sizeString(st.Size()), time.Since(started).Seconds())
	if len(extra) > 0 {
		fmt.Fprintf(out, "\n  Included %d memory-provider file(s) stored outside %s.\n", len(extra), o.Display)
	}
	if len(outside) > 0 {
		fmt.Fprintf(out, "\n  Skipped %d memory-provider path(s) outside your home directory (not portable):\n", len(outside))
		capped(out, outside, "    ")
	}
	if len(skipped) > 0 {
		fmt.Fprintln(out, "\n  Excluded directories:")
		for _, rel := range skipped {
			fmt.Fprintf(out, "    %s/\n", rel)
		}
	}
	if len(warnings) > 0 {
		fmt.Fprintf(out, "\n  Archive kept, but %d file(s) could not be added:\n", len(warnings))
		capped(out, warnings, "  ")
		return 1
	}
	fmt.Fprintf(out, "\nRestore with: hermes import %s\n", filepath.Base(path))
	if o.Keep > 0 && strings.HasPrefix(filepath.Base(path), fullPrefix) {
		if n := pruneZip(filepath.Dir(path), fullPrefix, filepath.Base(path), o.Keep); n > 0 {
			fmt.Fprintf(out, "  Pruned %d older %s*.zip (keeping %d).\n", n, fullPrefix, o.Keep)
		}
	}
	return 0
}

// PreMigration creates the same private, WAL-safe restore point as a full
// backup. A failed copy never rotates the last complete recovery point away.
func PreMigration(home string) (string, string, error) {
	lock, e := backupLock(home)
	if e != nil {
		return "", "", e
	}
	defer lock.Close()
	dir, e := safePath(home, "backups")
	if e != nil {
		return "", "", e
	}
	if e = os.MkdirAll(dir, 0700); e != nil {
		return "", "", e
	}
	if e = os.Chmod(dir, 0700); e != nil {
		return "", "", e
	}
	const prefix = "pre-migration-"
	base := prefix + time.Now().Format("2006-01-02-150405")
	path := filepath.Join(dir, base+".zip")
	for i := 2; exists(path); i++ {
		path = filepath.Join(dir, fmt.Sprintf("%s-%d.zip", base, i))
	}
	files, _, err := collect(home, path)
	if err != nil || len(files) == 0 {
		return "", "", err
	}
	if _, _, err = writeArchive(path, files, nil, true); err != nil {
		return "", "", err
	}
	st, err := os.Stat(path)
	if err != nil {
		return "", "", err
	}
	pruneZip(dir, prefix, filepath.Base(path), 5)
	return path, sizeString(st.Size()), nil
}
