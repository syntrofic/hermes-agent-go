package worktree

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type Options struct {
	Older                           *float64
	DryRun, TreesOnly, BranchesOnly bool
}

type Reclaim struct {
	Repo      string     `json:"repo"`
	DryRun    bool       `json:"dry_run"`
	Actions   []string   `json:"actions"`
	Preserved []Tree     `json:"preserved"`
	Sweep     []Decision `json:"sweep"`
}

func (r *Repo) stale(dry bool) []string {
	actions := []string{}
	for _, e := range r.external() {
		if !e.Missing || e.Locked {
			continue
		}
		if dry {
			actions = append(actions, "would prune stale registration "+e.Path)
		} else {
			actions = append(actions, "pruned stale registration "+e.Path)
		}
	}
	if len(actions) > 0 && !dry {
		if res := r.git(r.Root, "worktree", "prune"); !res.ok() {
			return []string{"failed to prune stale registrations: " + res.err().Error()}
		}
	}
	return actions
}

func (r *Repo) copyUntracked(tree Tree) (string, error) {
	base := filepath.Join(r.Home, "archive", "worktree-prune")
	if symlink(filepath.Dir(base)) || symlink(base) {
		return "", fmt.Errorf("unsafe archive path")
	}
	if err := os.MkdirAll(base, 0700); err != nil {
		return "", err
	}
	dest := filepath.Join(base, tree.Name+"-"+r.now().Format("20060102-150405"))
	if err := os.Mkdir(dest, 0700); err != nil {
		return "", err
	}
	for _, item := range tree.Untracked {
		if !filepath.IsLocal(item) {
			return "", fmt.Errorf("invalid untracked file")
		}
		err := filepath.WalkDir(filepath.Join(tree.Path, item), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(tree.Path, path)
			if err != nil || !filepath.IsLocal(rel) {
				return fmt.Errorf("invalid untracked path")
			}
			target := filepath.Join(dest, rel)
			if entry.IsDir() {
				return os.MkdirAll(target, 0755)
			}
			st, err := entry.Info()
			if err != nil || !st.Mode().IsRegular() {
				return fmt.Errorf("untracked path is not a regular file")
			}
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			src, err := os.Open(path)
			if err != nil {
				return err
			}
			defer src.Close()
			dst, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, st.Mode().Perm())
			if err != nil {
				return err
			}
			n, err := io.Copy(dst, src)
			if closeErr := dst.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				return err
			}
			if n != st.Size() {
				return fmt.Errorf("file changed while archiving")
			}
			return os.Chtimes(target, st.ModTime(), st.ModTime())
		})
		if err != nil {
			return "", err
		}
	}
	return dest, nil
}

func (r *Repo) reclaimTrees(out *Reclaim, opt Options, settings Settings) {
	records := r.trees(false, opt.Older)
	paths := []string{}
	owned := map[string]bool{}
	if !settings.classic() {
		for _, d := range out.Sweep {
			if d.Action != "skip-young" {
				owned[d.Path] = true
			}
		}
	}
	for _, t := range records {
		if !owned[t.Path] {
			paths = append(paths, t.Path)
		}
	}
	live := r.livePIDs(paths)
	pins := r.pins()
	for _, tree := range records {
		if owned[tree.Path] || len(live[tree.Path]) > 0 || pinReason(tree.Path, pins) != "" {
			continue
		}
		if tree.Verdict == "keep" {
			if !strings.Contains(tree.Reason, "kanban") && !strings.Contains(tree.Reason, "in use") {
				out.Preserved = append(out.Preserved, tree)
			}
			continue
		}
		if opt.DryRun {
			out.Actions = append(out.Actions, fmt.Sprintf("would remove %s (%s)", tree.Name, tree.Reason))
			continue
		}
		since := epoch(r.now())
		if _, why := r.recheck(tree, 0); why != "" {
			continue
		}
		if len(tree.Untracked) > 0 {
			target, err := r.copyUntracked(tree)
			if err != nil {
				out.Actions = append(out.Actions, "kept "+tree.Name+" (archive of untracked files failed)")
				continue
			}
			out.Actions = append(out.Actions, fmt.Sprintf("archived %d untracked file(s) → %s", len(tree.Untracked), target))
		}
		reg, why := r.recheck(tree, since)
		if why != "" {
			continue
		}
		tracked, untracked := r.dirty(tree.Path)
		if tracked || !slices.Equal(tree.Untracked, untracked) {
			continue
		}
		if _, why := r.blocker(tree.Path, false, nil); why != "" {
			continue
		}
		keep := tree.Verdict == "reap-keep-branch"
		fresh := r.publishState(tree, r.remoteHeads(), 50)
		if fresh == "unpushed" || !keep && fresh == "reap-keep-branch" {
			continue
		}
		if err := r.remove(tree, reg, keep); err != nil {
			out.Actions = append(out.Actions, fmt.Sprintf("failed to remove %s: %v", tree.Name, err))
		} else if keep {
			out.Actions = append(out.Actions, fmt.Sprintf("removed %s (branch %s kept — pushed open-PR lane)", tree.Name, tree.Branch))
		} else {
			out.Actions = append(out.Actions, "removed "+tree.Name)
		}
	}
	if !opt.DryRun {
		r.git(r.Root, "worktree", "prune")
	}
}

func (r *Repo) Prune(opt Options) Reclaim {
	result := Reclaim{Repo: r.Root, DryRun: opt.DryRun, Actions: []string{}, Preserved: []Tree{}, Sweep: []Decision{}}
	if !opt.DryRun && !r.ownsRoot() {
		return result
	}
	if !opt.BranchesOnly {
		s := r.Settings()
		result.Sweep = r.Plan(s, opt.Older)
		if !opt.DryRun && !s.classic() {
			result.Actions = append(result.Actions, r.execute(result.Sweep, s)...)
			result.Actions = append(result.Actions, r.expired(s.RetentionDays)...)
		}
		result.Actions = append(result.Actions, r.stale(opt.DryRun)...)
		r.reclaimTrees(&result, opt, s)
	}
	if !opt.TreesOnly {
		for _, b := range r.branches() {
			if b.Verdict != "delete" {
				continue
			}
			if opt.DryRun {
				result.Actions = append(result.Actions, fmt.Sprintf("would delete branch %s (%s)", b.Name, b.Reason))
			} else if err := r.deleteBranch(b.Name, b.tip); err != nil {
				result.Actions = append(result.Actions, fmt.Sprintf("failed to delete %s: %v", b.Name, err))
			} else {
				result.Actions = append(result.Actions, "deleted branch "+b.Name)
			}
		}
	}
	return result
}
