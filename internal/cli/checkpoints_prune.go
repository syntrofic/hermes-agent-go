package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// Official agent/checkpoints/maintenance.prune_checkpoints, agent/checkpoints/pruning.Pruner,
// hermes_cli/gitlock.clear_stale_tmp_packs and hermes_cli/checkpoints.cmd_prune.

func init() { Register("checkpoints prune", cmdCheckpointsPrune) }

// ckptGitTimeout is manager._GIT_TIMEOUT: HERMES_CHECKPOINT_TIMEOUT clamped to 10..60 (default 30).
func ckptGitTimeout() time.Duration {
	n := 30
	if v := strings.TrimSpace(os.Getenv("HERMES_CHECKPOINT_TIMEOUT")); v != "" {
		if x, err := strconv.Atoi(v); err == nil {
			n = x
		}
	}
	return time.Duration(max(10, min(60, n))) * time.Second
}

// ckptGitEnv is manager._git_env: the inherited environment with the store redirect and config isolation.
func ckptGitEnv(store, workdir string, extra map[string]string) []string {
	env := []string{}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_NAMESPACE", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
			"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM":
			continue
		}
		if _, over := extra[k]; over {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "GIT_DIR="+store, "GIT_WORK_TREE="+workdir, "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_SYSTEM="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	for k, v := range extra {
		env = append(env, k+"="+v)
	}
	return env
}

// ckptRunGit is manager._run_git: (ok, stripped stdout, stripped stderr).
func ckptRunGit(args []string, store, workdir string, timeout time.Duration, extra map[string]string) (bool, string, string) {
	st, err := os.Stat(workdir)
	if err != nil {
		return false, "", "working directory not found: " + workdir
	}
	if !st.IsDir() {
		return false, "", "working directory is not a directory: " + workdir
	}
	git, err := exec.LookPath("git")
	if err != nil {
		return false, "", "git is not installed or not on PATH"
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, git, args...)
	cmd.Env = ckptGitEnv(store, workdir, extra)
	cmd.Dir = workdir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	var so, se strings.Builder
	cmd.Stdout, cmd.Stderr = &so, &se
	err = cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return false, "", fmt.Sprintf("git timed out after %ds: %s", int(timeout.Seconds()), strings.Join(append([]string{git}, args...), " "))
	}
	return err == nil, strings.TrimSpace(so.String()), strings.TrimSpace(se.String())
}

type ckptPruneError struct{ msg string }

func (e *ckptPruneError) Error() string { return e.msg }

// ckptPruner is pruning.Pruner bound to the v2 store.
type ckptPruner struct {
	store, cwd string
	timeout    time.Duration
}

func (p ckptPruner) git(args []string, timeout time.Duration, extra map[string]string) (string, error) {
	if timeout == 0 {
		timeout = p.timeout
	}
	ok, out, errS := ckptRunGit(args, p.store, p.cwd, timeout, extra)
	if !ok {
		return "", &ckptPruneError{fmt.Sprintf("checkpoint %s failed: %s", args[0], errS)}
	}
	return out, nil
}

func (p ckptPruner) reclaim() error {
	if _, err := p.git([]string{"reflog", "expire", "--expire=now", "--all"}, 0, nil); err != nil {
		return err
	}
	if _, err := p.git([]string{"gc", "--prune=now", "--quiet"}, p.timeout*3, nil); err != nil {
		return err
	}
	for _, name := range []string{"refs/heads", "branches"} {
		if err := os.MkdirAll(filepath.Join(p.store, name), 0o777); err != nil {
			return err
		}
	}
	os.Remove(filepath.Join(p.store, ".gc-pending"))
	return nil
}

func (p ckptPruner) gcPending() bool {
	_, err := os.Stat(filepath.Join(p.store, ".gc-pending"))
	return err == nil
}

func (p ckptPruner) commits(ref string) ([]string, error) {
	out, err := p.git([]string{"rev-list", "--reverse", ref}, 0, nil)
	if err != nil {
		return nil, err
	}
	cs := pySplitLines(out)
	if len(cs) == 0 {
		return nil, &ckptPruneError{"checkpoint ref has no readable history: " + ref}
	}
	return cs, nil
}

func pySplitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

func (p ckptPruner) rewrite(ref string, original, keep []string, gc bool) error {
	parent := ""
	for _, sha := range keep {
		meta, err := p.git([]string{"log", "-1", "--format=%T%x00%aI%x00%cI%x00%B", sha}, 0, nil)
		if err != nil {
			return err
		}
		f := strings.SplitN(meta, "\x00", 4)
		if len(f) != 4 {
			return &ckptPruneError{"invalid checkpoint metadata: " + sha}
		}
		args := []string{"commit-tree", f[0], "--no-gpg-sign", "-m", f[3]}
		if parent != "" {
			args = append(args, "-p", parent)
		}
		parent, err = p.git(args, 0, map[string]string{"GIT_AUTHOR_DATE": f[1], "GIT_COMMITTER_DATE": f[2]})
		if err != nil {
			return err
		}
		if parent == "" {
			return &ckptPruneError{"commit-tree returned no checkpoint identity"}
		}
	}
	if parent == "" {
		return &ckptPruneError{"cannot remove a project's last snapshot"}
	}
	if _, err := p.git([]string{"update-ref", ref, parent, original[len(original)-1]}, 0, nil); err != nil {
		return err
	}
	if gc {
		return p.reclaim()
	}
	if f, err := os.OpenFile(filepath.Join(p.store, ".gc-pending"), os.O_CREATE|os.O_WRONLY, 0o666); err == nil {
		f.Close()
	}
	return nil
}

// enforceSize is Pruner.enforce_size (periodic prune: gc per round, 20 rounds at most).
func (p ckptPruner) enforceSize(capBytes int64) (bool, error) {
	if capBytes <= 0 || dirSizeBytes(p.store) <= capBytes {
		return true, nil
	}
	if err := p.reclaim(); err != nil {
		return false, err
	}
	if dirSizeBytes(p.store) <= capBytes {
		return true, nil
	}
	out, err := p.git([]string{"for-each-ref", "--format=%(refname)", "refs/hermes"}, 0, nil)
	if err != nil {
		return false, err
	}
	refs := pySplitLines(out)
	for round := 0; round < 20; round++ {
		changed := false
		for _, ref := range refs {
			cs, err := p.commits(ref)
			if err != nil {
				return false, err
			}
			if len(cs) <= 1 {
				continue
			}
			if err := p.rewrite(ref, cs, cs[1:], true); err != nil {
				return false, err
			}
			changed = true
			if dirSizeBytes(p.store) <= capBytes {
				return true, nil
			}
		}
		if !changed {
			break
		}
	}
	return false, nil
}

// gitProcRunning is gitlock._git_proc_running on Linux (psutil name scan); fails closed.
var gitProcRunning = gitProcRunningProc

func gitProcRunningProc() bool {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return true
	}
	self := strconv.Itoa(os.Getpid())
	for _, e := range ents {
		if _, err := strconv.Atoi(e.Name()); err != nil || e.Name() == self {
			continue
		}
		comm, err := os.ReadFile(filepath.Join("/proc", e.Name(), "comm"))
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(comm))
		if len(name) >= 15 { // comm is truncated; psutil falls back to the cmdline argv[0]
			if cl, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline")); err == nil {
				if a0, _, _ := strings.Cut(string(cl), "\x00"); a0 != "" {
					if b := filepath.Base(a0); strings.HasPrefix(b, name) {
						name = b
					}
				}
			}
		}
		if isGitProgram(name) {
			return true
		}
	}
	return false
}

// isGitProgram is _early_recovery._git_program != None.
func isGitProgram(arg0 string) bool {
	s := strings.TrimSpace(arg0)
	if i := strings.LastIndexAny(s, `/\`); i >= 0 {
		s = s[i+1:]
	}
	s = strings.TrimSuffix(strings.ToLower(s), ".exe")
	return s == "git" || strings.HasPrefix(s, "git-")
}

// clearStaleTmpPacks is gitlock.clear_stale_tmp_packs (10-minute age floor, skipped while git runs).
func clearStaleTmpPacks(repo string) []string {
	pack := filepath.Join(repo, "objects", "pack")
	if st, err := os.Stat(filepath.Join(repo, ".git")); err == nil && st.IsDir() {
		pack = filepath.Join(repo, ".git", "objects", "pack")
	}
	if st, err := os.Stat(pack); err != nil || !st.IsDir() {
		return nil
	}
	if gitProcRunning() {
		return nil
	}
	cutoff := time.Now().Add(-10 * time.Minute)
	var removed []string
	for _, d := range []struct {
		dir      string
		prefixes []string
	}{{pack, []string{"tmp_pack_", "tmp_idx_", "tmp_rev_", "tmp_mtimes_", ".tmp-"}},
		{filepath.Join(filepath.Dir(pack), "info", "commit-graphs"), []string{"tmp_graph_"}}} {
		for _, name := range listdirRaw(d.dir) {
			hit := false
			for _, pf := range d.prefixes {
				hit = hit || strings.HasPrefix(name, pf)
			}
			if !hit {
				continue
			}
			p := filepath.Join(d.dir, name)
			if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.ModTime().Before(cutoff) {
				if os.Remove(p) == nil {
					removed = append(removed, p)
				}
			}
		}
	}
	return removed
}

// listdirRaw is os.listdir: directory order, no sorting.
func listdirRaw(dir string) []string {
	f, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer f.Close()
	names, _ := f.Readdirnames(-1)
	return names
}

// pyIsMount is os.path.ismount on POSIX.
func pyIsMount(p string) bool {
	st, err := os.Lstat(p)
	if err != nil || st.Mode()&os.ModeSymlink != 0 {
		return false
	}
	pst, err := os.Lstat(filepath.Join(p, ".."))
	if err != nil {
		return false
	}
	a, b := st.Sys().(*syscall.Stat_t), pst.Sys().(*syscall.Stat_t)
	return a.Dev != b.Dev || a.Ino == b.Ino
}

// workdirObservablyGone is maintenance._workdir_is_observably_gone.
func workdirObservablyGone(workdir string, parentDev, parentIno *uint64, requireIdentity bool) bool {
	if workdir == "" {
		return false
	}
	path := filepath.Clean(workdir)
	if _, err := os.Stat(path); err == nil {
		return false
	} else if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
		return false
	}
	parent := filepath.Dir(path)
	if parent == path {
		return false
	}
	pst, err := os.Stat(parent)
	if err != nil || !pst.IsDir() {
		return false
	}
	if parentDev != nil && parentIno != nil {
		s := pst.Sys().(*syscall.Stat_t)
		if uint64(s.Dev) != *parentDev || uint64(s.Ino) != *parentIno {
			return false
		}
	} else if requireIdentity {
		return false
	}
	f, err := os.Open(parent)
	if err != nil {
		return false
	}
	names, err := f.Readdirnames(1)
	f.Close()
	if len(names) > 0 {
		return true
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	return pyIsMount(parent)
}

// metaInt returns a JSON int (not bool, not float) from project metadata, like isinstance(x, int).
func metaInt(v any) *uint64 {
	f, ok := v.(float64)
	if !ok || f != math.Trunc(f) || f < 0 {
		return nil
	}
	u := uint64(f)
	return &u
}

// pyFloatOr0 is float(meta.get(key, 0) or 0); unparseable values count as 0.
func pyFloatOr0(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case bool:
		if x {
			return 1
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
			return f
		}
	}
	return 0
}

type ckptPruneResult struct {
	Scanned, DeletedOrphan, DeletedStale, Errors int
	BytesFreed                                   int64
}

// pruneCheckpoints is maintenance.prune_checkpoints; allow == nil means no orphan allowlist.
func pruneCheckpoints(retentionDays int, deleteOrphans bool, maxTotalMB int, allow map[string]bool) ckptPruneResult {
	base := checkpointBase()
	var r ckptPruneResult
	if _, err := os.Stat(base); err != nil {
		return r
	}
	if err := withCheckpointStoreLock(base, func() error {
		pruneCheckpointsLocked(base, &r, retentionDays, deleteOrphans, maxTotalMB, allow)
		return nil
	}); err != nil {
		r.Errors++
	}
	return r
}

func pruneCheckpointsLocked(base string, r *ckptPruneResult, retentionDays int, deleteOrphans bool, maxTotalMB int, allow map[string]bool) {
	sizeBefore := dirSizeBytes(base)
	cutoff := 0.0
	if retentionDays > 0 {
		cutoff = float64(time.Now().UnixNano())/1e9 - float64(retentionDays)*86400
	}
	mtime := func(st os.FileInfo) float64 { return float64(st.ModTime().UnixNano()) / 1e9 }
	for _, name := range listdirRaw(base) {
		child := filepath.Join(base, name)
		st, err := os.Stat(child)
		if err != nil || !st.IsDir() || name == "store" || !strings.HasPrefix(name, "legacy-") {
			continue
		}
		if retentionDays <= 0 || mtime(st) >= cutoff {
			continue
		}
		size := dirSizeBytes(child)
		if err := rmtreeForce(child); err != nil {
			r.Errors++
			continue
		}
		r.BytesFreed += size
		r.DeletedStale++
	}
	for _, repo := range preV2ShadowRepos(base) {
		r.Scanned++
		reason := ""
		if deleteOrphans && !repo.MarkerUnreadable &&
			(repo.Workdir == nil || workdirObservablyGone(*repo.Workdir, nil, nil, false)) &&
			(allow == nil || allow[repo.Path]) {
			reason = "orphan"
		}
		if reason == "" && retentionDays > 0 {
			newest := 0.0
			filepath.Walk(repo.Path, func(p string, info os.FileInfo, err error) error {
				if err != nil || p == repo.Path {
					return nil
				}
				if st, err := os.Stat(p); err == nil {
					newest = math.Max(newest, mtime(st))
				}
				return nil
			})
			if newest > 0 && newest < cutoff {
				reason = "stale"
			}
		}
		if reason == "" {
			continue
		}
		size := dirSizeBytes(repo.Path)
		if err := rmtreeForce(repo.Path); err != nil {
			r.Errors++
			continue
		}
		r.BytesFreed += size
		if reason == "orphan" {
			r.DeletedOrphan++
		} else {
			r.DeletedStale++
		}
	}
	store := filepath.Join(base, "store")
	if _, err := os.Stat(filepath.Join(store, "HEAD")); err == nil {
		clearStaleTmpPacks(store)
		for _, m := range listCkptProjects(store) {
			r.Scanned++
			wd, _ := m.Meta["workdir"].(string)
			reason := ""
			if deleteOrphans &&
				(wd == "" || workdirObservablyGone(wd, metaInt(m.Meta["workdir_parent_dev"]), metaInt(m.Meta["workdir_parent_ino"]), true)) &&
				(allow == nil || allow[m.Hash]) {
				reason = "orphan"
			} else if retentionDays > 0 {
				if lt := pyFloatOr0(m.Meta["last_touch"]); lt > 0 && lt < cutoff {
					reason = "stale"
				}
			}
			if reason == "" {
				continue
			}
			if ok, _, _ := ckptRunGit([]string{"update-ref", "-d", "refs/hermes/" + m.Hash}, store, base, ckptGitTimeout(), nil); !ok {
				r.Errors++
				return
			}
			os.Remove(filepath.Join(store, "indexes", m.Hash))
			os.Remove(filepath.Join(store, "projects", m.Hash+".json"))
			if reason == "orphan" {
				r.DeletedOrphan++
			} else {
				r.DeletedStale++
			}
		}
		p := ckptPruner{store: store, cwd: base, timeout: ckptGitTimeout()}
		err := func() error {
			if r.DeletedOrphan+r.DeletedStale > 0 || p.gcPending() {
				if err := p.reclaim(); err != nil {
					return err
				}
			}
			ok, err := p.enforceSize(int64(maxTotalMB) * 1024 * 1024)
			if err == nil && !ok {
				r.Errors++
			}
			return err
		}()
		if err != nil {
			r.Errors++
		}
	}
	if delta := sizeBefore - dirSizeBytes(base); delta > r.BytesFreed {
		r.BytesFreed = delta
	}
}

func cmdCheckpointsPrune(c *Ctx) int {
	deleteOrphans := !boolArg(c, "keep_orphans")
	var allow map[string]bool
	if deleteOrphans && !boolArg(c, "force") {
		info := checkpointStoreStatus()
		var orphans []ckptProject
		var pre []ckptPreV2
		for _, p := range info.Projects {
			if !p.Exists {
				orphans = append(orphans, p)
			}
		}
		for _, p := range info.PreV2 {
			if !p.Exists {
				pre = append(pre, p)
			}
		}
		if len(orphans)+len(pre) > 0 {
			fmt.Fprintf(c.Stdout, "This will permanently delete %d orphan checkpoint project(s) whose workdir is not currently reachable:\n", len(orphans)+len(pre))
			fmt.Fprintln(c.Stdout)
			for _, p := range orphans {
				wd := p.Workdir
				if wd == "" {
					wd = "(unknown)"
				}
				fmt.Fprintf(c.Stdout, "  %s  (%d commit(s))\n", wd, p.Commits)
			}
			for _, p := range pre {
				wd := "(unknown)"
				if p.Workdir != nil && *p.Workdir != "" {
					wd = *p.Workdir
				}
				fmt.Fprintf(c.Stdout, "  %s  (pre-v2 shadow repo)\n", wd)
			}
			fmt.Fprintln(c.Stdout)
			fmt.Fprintln(c.Stdout, "A workdir can be unreachable because the project was deleted,")
			fmt.Fprintln(c.Stdout, "or because an external volume / network share / VPN is down.")
			fmt.Fprintln(c.Stdout, "Pass --keep-orphans to prune stale entries only.")
			if !ckptAsk(c, "Delete these orphan projects?") {
				fmt.Fprintln(c.Stdout, "Aborted.")
				return 1
			}
		}
		allow = map[string]bool{}
		for _, p := range orphans {
			allow[p.Hash] = true
		}
		for _, p := range pre {
			allow[p.Path] = true
		}
	}
	ret, maxMB := intArg(c, "retention_days", 7), intArg(c, "max_size_mb", 500)
	fmt.Fprintln(c.Stdout, "Pruning checkpoint store…")
	fmt.Fprintf(c.Stdout, "  retention_days:    %d\n", ret)
	fmt.Fprintf(c.Stdout, "  delete_orphans:    %s\n", pyBoolStr(deleteOrphans))
	fmt.Fprintf(c.Stdout, "  max_total_size_mb: %d\n", maxMB)
	fmt.Fprintln(c.Stdout)
	r := pruneCheckpoints(ret, deleteOrphans, maxMB, allow)
	fmt.Fprintf(c.Stdout, "Scanned:         %d\n", r.Scanned)
	fmt.Fprintf(c.Stdout, "Deleted orphan:  %d\n", r.DeletedOrphan)
	fmt.Fprintf(c.Stdout, "Deleted stale:   %d\n", r.DeletedStale)
	fmt.Fprintf(c.Stdout, "Errors:          %d\n", r.Errors)
	fmt.Fprintf(c.Stdout, "Bytes reclaimed: %s\n", formatBytes(r.BytesFreed))
	return 0
}

func pyBoolStr(b bool) string {
	if b {
		return "True"
	}
	return "False"
}

type ckptPreV2 struct {
	Path             string
	Workdir          *string
	Exists           bool
	MarkerUnreadable bool
}

// preV2ShadowRepos is manager._pre_v2_shadow_repos (directory order).
func preV2ShadowRepos(base string) []ckptPreV2 {
	var out []ckptPreV2
	for _, name := range listdirRaw(base) {
		child := filepath.Join(base, name)
		if st, err := os.Stat(child); err != nil || !st.IsDir() || name == "store" || strings.HasPrefix(name, "legacy-") {
			continue
		}
		if _, err := os.Stat(filepath.Join(child, "HEAD")); err != nil {
			continue
		}
		r := ckptPreV2{Path: child}
		marker := filepath.Join(child, "HERMES_WORKDIR")
		if _, err := os.Stat(marker); err == nil {
			raw, err := os.ReadFile(marker)
			if err != nil || !utf8Valid(raw) {
				r.MarkerUnreadable = true
			} else {
				w := strings.TrimSpace(strings.TrimPrefix(string(raw), "\ufeff"))
				r.Workdir = &w
			}
		}
		if r.Workdir != nil && *r.Workdir != "" {
			_, err := os.Stat(*r.Workdir)
			r.Exists = err == nil
		}
		out = append(out, r)
	}
	return out
}

type ckptMeta struct {
	Hash string
	Meta map[string]any
}

// listCkptProjects is manager._list_projects: projects/*.json in directory order (pathlib glob includes dotfiles).
func listCkptProjects(store string) []ckptMeta {
	dir := filepath.Join(store, "projects")
	var out []ckptMeta
	for _, name := range listdirRaw(dir) {
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		var meta map[string]any
		if json.Unmarshal([]byte(strings.TrimPrefix(string(raw), "\ufeff")), &meta) != nil || meta == nil {
			continue
		}
		out = append(out, ckptMeta{strings.TrimSuffix(name, ".json"), meta})
	}
	return out
}

func utf8Valid(b []byte) bool { return utf8.Valid(b) }
