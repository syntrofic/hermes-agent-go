package worktree

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type WorkingDiff struct {
	Stat      string
	Diff      string
	Untracked []string
}

// CollectWorkingDiff is used by the local operator's terminal. The dashboard
// uses the stricter single-file Review.Diff path and its own workspace policy.
func CollectWorkingDiff(cwd, mode string, paths []string) (WorkingDiff, error) {
	var out WorkingDiff
	args := []string{"diff", "--no-ext-diff", "--no-textconv"}
	switch mode {
	case "working":
	case "staged":
		args = append(args, "--cached")
	case "all":
		args = append(args, "HEAD")
	default:
		return out, fmt.Errorf("Unknown mode '%s'. Use: working, staged, all", mode)
	}
	if _, e := exec.LookPath("git"); e != nil {
		return out, errors.New("git is not installed or not on PATH.")
	}
	r := New(cwd, "")
	env := r.repoEnv(cwd)
	if env == nil {
		return out, errors.New("git could not be run safely for this repository.")
	}
	if !r.probe(cwd, env, nil, 5, "rev-parse", "--is-inside-work-tree").ok() {
		return out, errors.New("Not a git repository.")
	}
	spec := []string{}
	if len(paths) > 0 {
		spec = append(spec, "--")
		spec = append(spec, paths...)
	}
	stat := r.probe(cwd, env, nil, 15, append(append(args[:len(args):len(args)], "--stat"), spec...)...)
	diff := r.probe(cwd, env, nil, 30, append(args, spec...)...)
	if stat.code == 124 || diff.code == 124 {
		return out, errors.New("git diff timed out.")
	}
	out.Stat, out.Diff = stat.trim(), diff.trim()
	if mode == "staged" || len(paths) > 0 {
		return out, nil
	}
	items := r.probe(cwd, env, nil, 15, "ls-files", "--others", "--exclude-standard", "-z")
	if !items.ok() {
		return out, nil
	}
	chunks := []string{out.Diff}
	for _, rel := range strings.Split(items.stdout, "\x00") {
		if !filepath.IsLocal(rel) {
			continue
		}
		out.Untracked = append(out.Untracked, rel)
		if len(out.Untracked) > 50 {
			continue
		}
		fi, e := os.Lstat(filepath.Join(cwd, rel))
		if e != nil || !fi.Mode().IsRegular() {
			continue
		}
		d := r.probe(cwd, env, nil, 15, "diff", "--no-ext-diff", "--no-textconv", "--no-index", "--", os.DevNull, rel)
		if d.code == 1 && d.trim() != "" {
			chunks = append(chunks, strings.TrimRight(d.stdout, "\n"))
		}
	}
	if n := len(out.Untracked) - 50; n > 0 {
		chunks = append(chunks, fmt.Sprintf("... (%d more untracked files not shown)", n))
	}
	out.Diff = strings.TrimSpace(strings.Join(chunks, "\n"))
	return out, nil
}
