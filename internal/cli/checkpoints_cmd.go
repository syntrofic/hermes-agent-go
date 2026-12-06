package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// Official hermes_cli/checkpoints.py + agent/checkpoints/maintenance.py (status, clear, clear-legacy).
func init() {
	Register("checkpoints", cmdCheckpointsStatus)
	Register("checkpoints status", cmdCheckpointsStatus)
	Register("checkpoints list", cmdCheckpointsStatus)
	Register("checkpoints clear", cmdCheckpointsClear)
	Register("checkpoints clear-legacy", cmdCheckpointsClearLegacy)
}

// formatBytes is hermes_cli.sizefmt.format_bytes.
func formatBytes(n int64) string {
	size := float64(n)
	if size < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	for _, u := range []string{"KB", "MB", "GB"} {
		size /= 1024
		if size < 1024 {
			return fmt.Sprintf("%.1f %s", size, u)
		}
	}
	return fmt.Sprintf("%.1f TB", size/1024)
}

func ckptFmtAge(ts any) string {
	var f float64
	switch x := ts.(type) {
	case float64:
		f = x
	case string:
		v, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return "—"
		}
		f = v
	default:
		return "—"
	}
	age := float64(time.Now().UnixNano())/1e9 - f
	if age < 0 {
		return "now"
	}
	for _, b := range []struct {
		bound, div float64
		unit       string
	}{{60, 1, "s"}, {3600, 60, "m"}, {86400, 3600, "h"}} {
		if age < b.bound {
			return fmt.Sprintf("%d%s ago", int(age/b.div), b.unit)
		}
	}
	return fmt.Sprintf("%dd ago", int(age/86400))
}

// dirSizeBytes is manager._dir_size_bytes: regular files under path (symlinks followed for files).
func dirSizeBytes(path string) int64 {
	var total int64
	filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == path {
			return nil
		}
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			total += st.Size()
		}
		return nil
	})
	return total
}

type ckptProject struct {
	Hash, Workdir string
	Exists        bool
	LastTouch     any
	Commits       int
}

type ckptArchive struct {
	Name  string
	Size  int64
	MTime float64
}

type ckptStatus struct {
	Base                         string
	StoreSize, LegacySize, Total int64
	Projects                     []ckptProject
	Legacy                       []ckptArchive
}

func checkpointBase() string { return filepath.Join(home.Dir(), "checkpoints") }

func ckptGitCount(store, ref string) int {
	cmd := exec.Command("git", "rev-list", "--count", ref)
	env := []string{}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_NAMESPACE", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
			"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM":
			continue
		}
		env = append(env, kv)
	}
	cmd.Env = append(env, "GIT_DIR="+store, "GIT_WORK_TREE="+filepath.Dir(store), "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_SYSTEM="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	cmd.Dir = filepath.Dir(store)
	out, err := cmd.Output()
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0
	}
	return n
}

// checkpointStoreStatus is maintenance.store_status.
func checkpointStoreStatus() ckptStatus {
	base := checkpointBase()
	out := ckptStatus{Base: base}
	if _, err := os.Stat(base); err != nil {
		return out
	}
	store := filepath.Join(base, "store")
	if _, err := os.Stat(store); err == nil {
		out.StoreSize = dirSizeBytes(store)
		if _, err := os.Stat(filepath.Join(store, "HEAD")); err == nil {
			metas, _ := filepath.Glob(filepath.Join(store, "projects", "*.json"))
			for _, mp := range metas {
				raw, err := os.ReadFile(mp)
				if err != nil {
					continue
				}
				var meta map[string]any
				if json.Unmarshal([]byte(strings.TrimPrefix(string(raw), "\ufeff")), &meta) != nil || meta == nil {
					continue
				}
				h := strings.TrimSuffix(filepath.Base(mp), ".json")
				wd, _ := meta["workdir"].(string)
				exists := false
				if wd != "" {
					_, err := os.Stat(wd)
					exists = err == nil
				}
				out.Projects = append(out.Projects, ckptProject{Hash: h, Workdir: wd, Exists: exists,
					LastTouch: meta["last_touch"], Commits: ckptGitCount(store, "refs/hermes/"+h)})
			}
		}
	}
	ents, _ := os.ReadDir(base)
	for _, e := range ents {
		if e.IsDir() && strings.HasPrefix(e.Name(), "legacy-") {
			p := filepath.Join(base, e.Name())
			size := dirSizeBytes(p)
			out.LegacySize += size
			var mt float64
			if st, err := os.Stat(p); err == nil {
				mt = float64(st.ModTime().UnixNano()) / 1e9
			}
			out.Legacy = append(out.Legacy, ckptArchive{e.Name(), size, mt})
		}
	}
	out.Total = dirSizeBytes(base)
	return out
}

func lastTouchKey(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	}
	return 0
}

func printCkptArchives(c *Ctx, as []ckptArchive) {
	for _, a := range as {
		fmt.Fprintf(c.Stdout, "  %s  %10s\n", pyLJust(a.Name, 40), formatBytes(a.Size))
	}
}

func cmdCheckpointsStatus(c *Ctx) int {
	info := checkpointStoreStatus()
	fmt.Fprintf(c.Stdout, "Checkpoint base: %s\n", info.Base)
	fmt.Fprintf(c.Stdout, "Total size:      %s\n", formatBytes(info.Total))
	fmt.Fprintf(c.Stdout, "  store/         %s\n", formatBytes(info.StoreSize))
	fmt.Fprintf(c.Stdout, "  legacy-*       %s\n", formatBytes(info.LegacySize))
	fmt.Fprintf(c.Stdout, "Projects:        %d\n", len(info.Projects))
	projects := append([]ckptProject{}, info.Projects...)
	sort.SliceStable(projects, func(i, j int) bool { return lastTouchKey(projects[i].LastTouch) > lastTouchKey(projects[j].LastTouch) })
	if len(projects) > 0 {
		fmt.Fprintln(c.Stdout)
		fmt.Fprintf(c.Stdout, "  %s  %7s  %12s  STATE\n", pyLJust("WORKDIR", 60), "COMMITS", "LAST TOUCH")
		limit := intArg(c, "limit", 20)
		if limit == 0 {
			limit = 20
		}
		if limit < 0 {
			limit = max(0, len(projects)+limit)
		}
		for i, p := range projects {
			if i >= limit {
				break
			}
			wd := p.Workdir
			if wd == "" {
				wd = "(unknown)"
			}
			if r := []rune(wd); len(r) > 60 {
				wd = "…" + string(r[len(r)-59:])
			}
			state := "orphan"
			if p.Exists {
				state = "live"
			}
			fmt.Fprintf(c.Stdout, "  %s  %7d  %12s  %s\n", pyLJust(wd, 60), p.Commits, ckptFmtAge(p.LastTouch), state)
		}
	}
	if len(info.Legacy) > 0 {
		legacy := append([]ckptArchive{}, info.Legacy...)
		sort.SliceStable(legacy, func(i, j int) bool { return legacy[i].MTime > legacy[j].MTime })
		fmt.Fprintln(c.Stdout)
		fmt.Fprintf(c.Stdout, "Legacy archives (%d):\n", len(legacy))
		printCkptArchives(c, legacy)
		fmt.Fprintln(c.Stdout)
		fmt.Fprintln(c.Stdout, "Clear with: hermes checkpoints clear-legacy")
	}
	return 0
}

func ckptConfirmed(c *Ctx, prompt string) bool {
	if boolArg(c, "force") {
		return true
	}
	fmt.Fprintf(c.Stdout, "%s [y/N]: ", prompt)
	line, err := bufio.NewReader(c.Stdin).ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(c.Stdout)
	} else if a := strings.ToLower(strings.TrimSpace(line)); a == "y" || a == "yes" {
		return true
	}
	fmt.Fprintln(c.Stdout, "Aborted.")
	return false
}

// withCheckpointStoreLock is pruning.store_lock: a non-blocking flock on <parent>/.<base>.lock.
func withCheckpointStoreLock(base string, fn func() error) error {
	abs, _ := filepath.Abs(base)
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		abs = r
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(filepath.Dir(abs), "."+filepath.Base(abs)+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("checkpoint store is busy: %s", base)
	}
	return fn()
}

func rmtreeForce(p string) error {
	filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			os.Chmod(q, 0o700)
		}
		return nil
	})
	return os.RemoveAll(p)
}

func cmdCheckpointsClear(c *Ctx) int {
	info := checkpointStoreStatus()
	base := checkpointBase()
	if _, err := os.Stat(base); info.Total == 0 && err != nil {
		fmt.Fprintln(c.Stdout, "Nothing to clear — checkpoint base does not exist.")
		return 0
	}
	fmt.Fprintf(c.Stdout, "This will delete the ENTIRE checkpoint base at %s\n", info.Base)
	fmt.Fprintf(c.Stdout, "  size:        %s\n", formatBytes(info.Total))
	fmt.Fprintf(c.Stdout, "  projects:    %d\n", len(info.Projects))
	fmt.Fprintf(c.Stdout, "  legacy dirs: %d\n", len(info.Legacy))
	fmt.Fprintln(c.Stdout)
	fmt.Fprintln(c.Stdout, "All /rollback history for every working directory will be lost.")
	if !ckptConfirmed(c, "Proceed?") {
		return 1
	}
	if _, err := os.Stat(base); err != nil {
		fmt.Fprintln(c.Stdout, "Could not clear checkpoint base (see logs).")
		return 2
	}
	size := dirSizeBytes(base)
	if err := withCheckpointStoreLock(base, func() error { return rmtreeForce(base) }); err != nil {
		fmt.Fprintln(c.Stdout, "Could not clear checkpoint base (see logs).")
		return 2
	}
	fmt.Fprintf(c.Stdout, "Cleared. Reclaimed %s.\n", formatBytes(size))
	return 0
}

func cmdCheckpointsClearLegacy(c *Ctx) int {
	info := checkpointStoreStatus()
	if len(info.Legacy) == 0 {
		fmt.Fprintln(c.Stdout, "No legacy archives to clear.")
		return 0
	}
	var total int64
	for _, a := range info.Legacy {
		total += a.Size
	}
	fmt.Fprintf(c.Stdout, "Found %d legacy archive(s), total %s:\n", len(info.Legacy), formatBytes(total))
	printCkptArchives(c, info.Legacy)
	fmt.Fprintln(c.Stdout)
	fmt.Fprintln(c.Stdout, "Legacy archives hold pre-v2 per-project shadow repos, moved aside")
	fmt.Fprintln(c.Stdout, "during the single-store migration. Delete when you're confident")
	fmt.Fprintln(c.Stdout, "you don't need the old /rollback history.")
	if !ckptConfirmed(c, "Delete all legacy archives?") {
		return 1
	}
	base := checkpointBase()
	var freed int64
	deleted, errs := 0, 0
	if err := withCheckpointStoreLock(base, func() error {
		ents, _ := os.ReadDir(base)
		for _, e := range ents {
			if !e.IsDir() || !strings.HasPrefix(e.Name(), "legacy-") {
				continue
			}
			p := filepath.Join(base, e.Name())
			size := dirSizeBytes(p)
			if err := rmtreeForce(p); err != nil {
				errs++
				continue
			}
			freed += size
			deleted++
		}
		return nil
	}); err != nil {
		errs++
	}
	fmt.Fprintf(c.Stdout, "Deleted %d archive(s), reclaimed %s.\n", deleted, formatBytes(freed))
	if errs > 0 {
		fmt.Fprintf(c.Stdout, "Could not delete %d archive(s) (see logs).\n", errs)
		return 2
	}
	return 0
}
