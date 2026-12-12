package checkpoints

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func dirSizeBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.Type().IsRegular() {
			if info, err := entry.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

func (s *store) commits(ref string) ([]string, error) {
	out, err := s.line("rev-list", "--reverse", ref)
	if err != nil {
		return nil, err
	}
	commits := strings.Fields(out)
	if len(commits) == 0 {
		return nil, fmt.Errorf("checkpoint ref %s has no readable history", ref)
	}
	return commits, nil
}

func (s *store) reclaim() error {
	for _, args := range [][]string{{"reflog", "expire", "--expire=now", "--all"}, {"gc", "--prune=now", "--quiet"}} {
		if _, err := s.git(nil, args...); err != nil {
			return err
		}
	}
	for _, name := range []string{"refs/heads", "branches"} {
		if err := os.MkdirAll(filepath.Join(s.path, name), 0700); err != nil {
			return err
		}
	}
	if err := os.Remove(filepath.Join(s.path, ".gc-pending")); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// rewrite publishes the retained revisions as one parent chain. The take-time
// trailer survives so rollback can still compare a checkpoint to its turn.
func (s *store) rewrite(ref string, original, keep []string, gc bool) error {
	parent := ""
	for _, sha := range keep {
		meta, err := s.line("log", "-1", "--format=%T%x00%aI%x00%cI%x00%B", sha)
		if err != nil {
			return err
		}
		fields := strings.SplitN(meta, "\x00", 4)
		if len(fields) != 4 {
			return fmt.Errorf("invalid checkpoint metadata: %s", sha)
		}
		args := []string{"commit-tree", fields[0], "--no-gpg-sign", "-m", fields[3]}
		if parent != "" {
			args = append(args, "-p", parent)
		}
		env := withEnv(s.env, map[string]string{
			"GIT_AUTHOR_DATE": fields[1], "GIT_COMMITTER_DATE": fields[2],
		})
		parent, err = s.gitEnv(env, nil, args...)
		if err != nil {
			return err
		}
		parent = strings.TrimSpace(parent)
		if parent == "" {
			return fmt.Errorf("commit-tree returned no checkpoint identity")
		}
	}
	if parent == "" {
		return fmt.Errorf("cannot remove a project's last snapshot")
	}
	if _, err := s.line("update-ref", ref, parent, original[len(original)-1]); err != nil {
		return err
	}
	if gc {
		return s.reclaim()
	}
	return os.WriteFile(filepath.Join(s.path, ".gc-pending"), nil, 0600)
}

func (s *store) trim(ref string, keep int) error {
	commits, err := s.commits(ref)
	if err != nil || len(commits) <= max(1, keep) {
		return err
	}
	return s.rewrite(ref, commits, commits[len(commits)-max(1, keep):], false)
}

// dropOneRound drops at most one oldest snapshot per project. Rewrites leave
// objects in place until maintenance runs Git GC, so repeatedly judging the
// unchanged store size would discard far more history than the cap requires.
func (s *store) dropOneRound(cap int64) (bool, error) {
	if cap <= 0 {
		return false, nil
	}
	if _, err := os.Stat(filepath.Join(s.path, ".gc-pending")); err == nil {
		return false, nil
	}
	if dirSizeBytes(s.path) <= cap {
		return false, nil
	}
	out, err := s.line("for-each-ref", "--format=%(refname)", "refs/hermes")
	if err != nil {
		return false, err
	}
	changed := false
	for _, ref := range strings.Fields(out) {
		commits, err := s.commits(ref)
		if err != nil {
			return changed, err
		}
		if len(commits) <= 1 {
			continue
		}
		if err := s.rewrite(ref, commits, commits[1:], false); err != nil {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}

func (s *store) enforceSize(cap int64) error {
	if cap <= 0 || dirSizeBytes(s.path) <= cap {
		return nil
	}
	if err := s.reclaim(); err != nil {
		return err
	}
	if dirSizeBytes(s.path) <= cap {
		return nil
	}
	out, err := s.line("for-each-ref", "--format=%(refname)", "refs/hermes")
	if err != nil {
		return err
	}
	refs := []string{}
	for _, ref := range strings.Fields(out) {
		commits, err := s.commits(ref)
		if err != nil {
			return err
		}
		if len(commits) > 1 {
			refs = append(refs, ref)
		}
	}
	for range 20 {
		if dirSizeBytes(s.path) <= cap {
			return nil
		}
		changed := false
		for _, ref := range refs {
			commits, err := s.commits(ref)
			if err != nil {
				return err
			}
			if len(commits) <= 1 {
				continue
			}
			if err := s.rewrite(ref, commits, commits[1:], true); err != nil {
				return err
			}
			changed = true
			if dirSizeBytes(s.path) <= cap {
				return nil
			}
		}
		if !changed {
			break
		}
	}
	return fmt.Errorf("checkpoint store still exceeds %s after pruning", strconv.FormatInt(cap, 10))
}
