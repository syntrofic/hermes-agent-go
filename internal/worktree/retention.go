package worktree

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

var lockReason = regexp.MustCompile(`(?s)^hermes (?:pid=(\d+)|session=\S+)(?: db=(.+))?$`)

// Only linked checkouts registered in this repository and rooted immediately
// below its real .worktrees directory can be reclaimed.
func (r *Repo) managedRegistration(path string, regs []registration) (registration, bool) {
	invalid := registration{}
	if symlink(r.managed()) || symlink(path) || symlink(filepath.Join(path, ".git")) || filepath.Dir(real(path)) != real(r.managed()) {
		return invalid, false
	}
	for _, reg := range regs {
		if real(reg.path) != real(path) {
			continue
		}
		common := r.out(r.Root, "rev-parse", "--git-common-dir")
		if common == "" {
			return invalid, false
		}
		link, err := os.ReadFile(filepath.Join(path, ".git"))
		if err != nil {
			return invalid, false
		}
		gitdir, ok := strings.CutPrefix(strings.TrimPrefix(string(link), "\ufeff"), "gitdir:")
		admin := real(relPath(path, strings.TrimSpace(gitdir)))
		if !ok || filepath.Dir(admin) != real(filepath.Join(relPath(r.Root, common), "worktrees")) {
			return invalid, false
		}
		backlink, err := os.ReadFile(filepath.Join(admin, "gitdir"))
		if err != nil || real(relPath(admin, strings.TrimSpace(string(backlink)))) != real(filepath.Join(path, ".git")) {
			return invalid, false
		}
		return reg, true
	}
	return invalid, false
}

func (r *Repo) lockState(reg registration) string {
	if !reg.locked {
		return ""
	}
	if !strings.HasPrefix(reg.lock, "hermes ") {
		return "dead"
	}
	groups := lockReason.FindStringSubmatch(reg.lock)
	if groups == nil {
		return "live"
	}
	if groups[1] != "" {
		pid, err := strconv.Atoi(groups[1])
		if err != nil || pid <= 0 || proc.PidExists(pid) {
			return "live"
		}
	}
	if groups[2] == "" {
		if groups[1] != "" {
			return "dead"
		}
		return "live"
	}
	dbfile := groups[2]
	if dirExists(dbfile) {
		dbfile = store.DefaultPath(dbfile)
	}
	if !exists(dbfile) {
		return "dead"
	}
	if st, err := os.Stat(dbfile); err != nil || !st.Mode().IsRegular() {
		return "live"
	}
	db, err := store.OpenReadOnly(dbfile)
	if err != nil {
		return "live"
	}
	defer db.Close()
	rows, err := db.SQL.Query(`SELECT s.cwd FROM sessions s WHERE s.cwd IS NOT NULL AND (s.message_count>0 OR EXISTS (SELECT 1 FROM session_admissions a WHERE a.target_session_id=s.id AND a.status!='terminal'))`)
	if err != nil {
		return "live"
	}
	defer rows.Close()
	root := real(reg.path)
	for rows.Next() {
		var cwd string
		if rows.Scan(&cwd) != nil || cwd != "" && inside(root, real(cwd)) {
			return "live"
		}
	}
	if rows.Err() != nil {
		return "live"
	}
	return "dead"
}

func (r *Repo) pins() map[string]string {
	root := home.RootForEnvHome(r.Home, r.Home)
	profiles := []string{root}
	entries, _ := os.ReadDir(filepath.Join(root, "profiles"))
	for _, e := range entries {
		if e.IsDir() {
			profiles = append(profiles, filepath.Join(root, "profiles", e.Name()))
		}
	}
	pins := map[string]string{}
	for _, dir := range profiles {
		db, err := store.OpenReadOnly(store.DefaultPath(dir))
		if err != nil {
			continue
		}
		rows, err := db.SQL.Query(`SELECT subagent_id,record_json,state,expires_at FROM resumable_subagents WHERE pinned=1 AND state IN ('resumable','superseded','running','claimed') AND (expires_at IS NULL OR expires_at>?) ORDER BY updated_at DESC`, epoch(r.now()))
		if err != nil {
			db.Close()
			continue
		}
		for rows.Next() {
			var sid, raw, state string
			var expiry sql.NullFloat64
			var record struct {
				Paths    []string `json:"pin_paths"`
				CWD      string   `json:"cwd"`
				Worktree struct {
					Path string `json:"path"`
				} `json:"worktree"`
			}
			if rows.Scan(&sid, &raw, &state, &expiry) != nil || json.Unmarshal([]byte(raw), &record) != nil {
				continue
			}
			if state == "running" || state == "claimed" {
				record.Paths = append(record.Paths, record.CWD, record.Worktree.Path)
			}
			until := "?"
			if expiry.Valid {
				until = time.Unix(int64(expiry.Float64), 0).Local().Format("2006-01-02 15:04")
			}
			for _, path := range record.Paths {
				if path != "" && pins[real(path)] == "" {
					pins[real(path)] = fmt.Sprintf("resumable subagent %s (pinned until %s)", sid, until)
				}
			}
		}
		rows.Close()
		db.Close()
	}
	return pins
}
func pinReason(path string, pins map[string]string) string {
	root := real(path)
	for p, why := range pins {
		if inside(root, p) {
			return why
		}
	}
	return ""
}

func (r *Repo) livePIDs(paths []string) map[string][]int {
	result := map[string][]int{}
	if len(paths) == 0 {
		return result
	}
	roots := map[string]string{}
	for _, p := range paths {
		roots[real(p)] = p
	}
	record := func(pid int, target string) bool {
		if pid <= 0 || !filepath.IsAbs(target) {
			return false
		}
		target = strings.TrimSuffix(target, " (deleted)")
		for root, p := range roots {
			if target == root || strings.HasPrefix(target, root+string(os.PathSeparator)) {
				result[p] = append(result[p], pid)
				return true
			}
		}
		return false
	}
	if runtime.GOOS == "linux" {
		processes, _ := os.ReadDir("/proc")
		for _, entry := range processes {
			pid, err := strconv.Atoi(entry.Name())
			if err != nil {
				continue
			}
			base := filepath.Join("/proc", entry.Name())
			path, _ := os.Readlink(filepath.Join(base, "cwd"))
			if record(pid, path) {
				continue
			}
			fds, _ := os.ReadDir(filepath.Join(base, "fd"))
			for _, fd := range fds {
				target, _ := os.Readlink(filepath.Join(base, "fd", fd.Name()))
				if record(pid, target) {
					break
				}
			}
		}
	} else {
		// Darwin has no /proc. Request machine-readable CWD records only.
		res := proc.Run(context.Background(), proc.Cmd{Argv: []string{"lsof", "-nP", "-a", "-d", "cwd", "-Fpn"}, Env: proc.EnvList(r.env), Timeout: 5 * time.Second, MaxOutput: 8 << 20})
		var pid int
		for _, line := range strings.Split(string(res.Stdout), "\n") {
			if len(line) < 2 {
				continue
			}
			switch line[0] {
			case 'p':
				pid, _ = strconv.Atoi(line[1:])
			case 'n':
				record(pid, line[1:])
			}
		}
		if res.Err != nil || res.TimedOut || res.Truncated {
			for _, p := range paths {
				result[p] = []int{os.Getpid()}
			}
		}
	}
	for _, pids := range result {
		sort.Ints(pids)
	}
	return result
}

func (r *Repo) hiddenEdits(path string) ([]string, error) {
	files := r.git(path, "ls-files", "-v", "-s", "-z")
	if !files.ok() {
		return nil, files.err()
	}
	var edits []string
	for _, record := range strings.Split(files.stdout, "\x00") {
		meta, rel, ok := strings.Cut(record, "\t")
		parts := strings.Fields(meta)
		if !ok || len(parts) != 4 || !(parts[0] == "S" || parts[0] == strings.ToLower(parts[0])) {
			continue
		}
		if !filepath.IsLocal(rel) {
			return nil, fmt.Errorf("unsafe index path")
		}
		file := filepath.Join(path, rel)
		if !exists(file) && parts[0] == "S" {
			continue
		}
		var data []byte
		var err error
		if parts[1] == "120000" {
			var target string
			target, err = os.Readlink(file)
			data = []byte(target)
		} else if st, e := os.Lstat(file); e == nil && st.Mode().IsRegular() {
			data, err = os.ReadFile(file)
		} else {
			edits = append(edits, rel)
			continue
		}
		if err != nil {
			return nil, err
		}
		if r.run(path, nil, data, 60, "hash-object", "--stdin", "--no-filters").trim() != parts[2] && r.run(path, nil, data, 60, "hash-object", "--stdin", "--path="+rel).trim() != parts[2] {
			edits = append(edits, rel)
		}
	}
	return edits, nil
}

var opaque = map[string]bool{"node_modules": true, ".venv": true, "venv": true, "__pycache__": true, ".pytest_cache": true, ".mypy_cache": true, ".ruff_cache": true, ".tox": true, ".next": true, ".turbo": true, ".cache": true, ".gradle": true}

func named(items []string) string {
	s := strings.Join(items[:min(5, len(items))], ", ")
	if len(items) > 5 {
		s += fmt.Sprintf(" (+%d more)", len(items)-5)
	}
	return s
}
func (r *Repo) blocker(path string, archive bool, large []Skipped) (string, string) {
	fail := func(err error) (string, string) {
		return "keep-unarchivable", "could not verify the tree is safe to remove: " + err.Error()
	}
	gd := r.git(path, "rev-parse", "--absolute-git-dir")
	if !gd.ok() {
		return fail(gd.err())
	}
	modules := filepath.Join(gd.trim(), "modules")
	if entries, err := os.ReadDir(modules); err == nil && len(entries) > 0 {
		return "keep-submodule-work", "submodule repository in " + modules + " would be deleted with the tree"
	} else if err != nil && !os.IsNotExist(err) {
		return fail(err)
	}
	staged := r.git(path, "ls-files", "--stage", "-z")
	if !staged.ok() {
		return fail(staged.err())
	}
	for _, line := range strings.Split(staged.stdout, "\x00") {
		_, rel, found := strings.Cut(line, "\t")
		if found && strings.HasPrefix(line, "160000 ") && (archive || exists(filepath.Join(path, rel, ".git"))) {
			return "keep-submodule-work", "submodule " + rel + " cannot be archived (gitlink only)"
		}
	}
	var count int
	var embedded string
	err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == filepath.Join(path, ".git") && d.IsDir() {
			return fs.SkipDir
		}
		if p == path || p == filepath.Join(path, ".git") {
			return nil
		}
		count++
		if count > 200000 {
			return fs.SkipAll
		}
		if !d.IsDir() {
			return nil
		}
		if exists(filepath.Join(p, ".git")) {
			embedded, _ = filepath.Rel(path, p)
			return fs.SkipAll
		}
		if opaque[d.Name()] {
			return fs.SkipDir
		}
		return nil
	})
	if err != nil {
		return fail(err)
	}
	if embedded != "" {
		return "keep-unarchivable", "embedded repository " + embedded + " cannot be archived"
	}
	if count > 200000 {
		return "keep-unarchivable", "over 200000 ignored entries; cannot rule out an embedded repository"
	}
	refs := r.git(path, "for-each-ref", "--format=%(refname)%00%(objectname)", "refs/worktree/", "refs/bisect/", "refs/rewritten/")
	if !refs.ok() {
		return fail(refs.err())
	}
	var private []string
	for _, line := range fields(refs.stdout) {
		name, sha, ok := strings.Cut(line, "\x00")
		if !ok {
			continue
		}
		res := r.git(path, "rev-list", "--max-count=1", sha, "--not", "--branches", "--tags", "--remotes", "--glob=refs/hermes/archive/*")
		if !res.ok() {
			return fail(res.err())
		}
		if res.trim() != "" {
			private = append(private, name)
		}
	}
	if len(private) > 0 {
		return "keep-worktree-refs", "per-worktree ref " + named(private) + " holds commits no branch has"
	}
	if len(large) > 0 {
		names := []string{}
		for _, s := range large {
			names = append(names, s.Path)
		}
		return "keep-large-untracked", "untracked file(s) over the archive size cap: " + named(names)
	}
	return "", ""
}
