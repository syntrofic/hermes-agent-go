package checkpoints

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type Restore struct {
	Success          bool     `json:"success"`
	Error            string   `json:"error,omitempty"`
	RestoredTo       string   `json:"restored_to,omitempty"`
	Reason           string   `json:"reason,omitempty"`
	Directory        string   `json:"directory,omitempty"`
	File             string   `json:"file,omitempty"`
	RestoredFiles    []string `json:"restored_files,omitempty"`
	SkippedUserEdits []string `json:"skipped_user_edits,omitempty"`
	SkippedOversize  []string `json:"skipped_oversize,omitempty"`
	FailedDeletes    []string `json:"failed_deletes,omitempty"`
	NestedRepos      []string `json:"nested_repositories,omitempty"`
}

type restorePlan struct {
	paths    []string
	skipped  []string
	ledgered bool
}

func resolvedPath(path string) (string, error) {
	path = filepath.Clean(path)
	current := path
	var tail []string
	for {
		real, err := filepath.EvalSymlinks(current)
		if err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				real = filepath.Join(real, tail[i])
			}
			return real, nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		// A dangling symlink is an existing path whose target Git must not
		// follow while restoring a file beneath it.
		if _, statErr := os.Lstat(current); statErr == nil || !os.IsNotExist(statErr) {
			return "", fmt.Errorf("cannot resolve %s", current)
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", err
		}
		tail = append(tail, filepath.Base(current))
		current = parent
	}
}

func (m *Manager) validateFile(file string) error {
	if strings.TrimSpace(file) == "" {
		return errors.New("Empty file path")
	}
	if filepath.IsAbs(file) {
		return fmt.Errorf("File path must be relative, got absolute path: %q", file)
	}
	path := filepath.Join(m.Dir, file)
	real, err := resolvedPath(path)
	if err != nil {
		return fmt.Errorf("File path escapes the working directory via traversal: %q", file)
	}
	if !within(m.Dir, real) {
		return fmt.Errorf("File path escapes the working directory via traversal: %q", file)
	}
	return nil
}

func gitlinkPaths(raw string) []string {
	var paths []string
	for _, record := range strings.Split(raw, "\x00") {
		meta, path, ok := strings.Cut(record, "\t")
		if !ok {
			continue
		}
		fields := strings.Fields(meta)
		if len(fields) == 3 && fields[0] == "160000" && fields[1] == "commit" {
			paths = append(paths, path)
		}
	}
	return paths
}

func intersectsNested(file string, nested []string) []string {
	requested := filepath.ToSlash(filepath.Clean(file))
	var blocked []string
	for _, repo := range nested {
		repo = filepath.ToSlash(repo)
		if strings.HasPrefix(requested, repo+"/") || strings.HasPrefix(repo, requested+"/") || requested == repo {
			blocked = append(blocked, repo)
		}
	}
	return blocked
}

func (s *store) selected(file, commit string) ([]string, []string, error) {
	scratch, err := os.MkdirTemp(s.path, "restore-inspect-")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(scratch)
	env := make(map[string]string, len(s.env)+1)
	for key, value := range s.env {
		env[key] = value
	}
	env["GIT_INDEX_FILE"] = filepath.Join(scratch, "index")
	delete(env, "GIT_LITERAL_PATHSPECS")
	run := func(args ...string) (string, error) {
		return s.gitEnv(env, nil, args...)
	}
	if _, err = run("read-tree", commit); err != nil {
		return nil, nil, err
	}
	raw, err := run("ls-files", "--stage", "--error-unmatch", "-z", "--", file)
	if err != nil {
		return nil, nil, fmt.Errorf("Restore selection matched no files in checkpoint: %s", file)
	}
	var paths, nested []string
	for _, record := range strings.Split(raw, "\x00") {
		meta, path, ok := strings.Cut(record, "\t")
		if !ok {
			continue
		}
		fields := strings.Fields(meta)
		if len(fields) != 3 {
			continue
		}
		if fields[0] == "160000" {
			nested = append(nested, path)
		} else {
			paths = append(paths, path)
		}
	}
	if len(paths) == 0 && len(nested) == 0 {
		return nil, nil, fmt.Errorf("Restore selection matched no files in checkpoint: %s", file)
	}
	return paths, nested, nil
}

func (s *store) safePlan(commit string) (restorePlan, error) {
	var plan restorePlan
	if _, err := s.stage(); err != nil {
		return plan, err
	}
	raw, err := s.git(nil, "diff", "--name-only", "-z", commit, "--cached")
	_, _ = s.line("read-tree", s.ref)
	if err != nil {
		return plan, fmt.Errorf("Could not compute changed files: %w", err)
	}
	ledger := s.ledger()
	if len(ledger) == 0 {
		plan.ledgered = true
		return plan, nil
	}
	plan.ledgered = true
	for _, rel := range strings.Split(raw, "\x00") {
		if rel == "" {
			continue
		}
		recorded, ok := ledger[filepath.Join(s.Dir, rel)]
		if !ok || recorded.SHA == "" {
			plan.skipped = append(plan.skipped, rel)
			continue
		}
		current := digest(filepath.Join(s.Dir, rel))
		existed := false
		if _, statErr := os.Lstat(filepath.Join(s.Dir, rel)); statErr == nil {
			existed = true
		}
		if current == "" && !existed || current == recorded.SHA {
			plan.paths = append(plan.paths, rel)
		} else {
			plan.skipped = append(plan.skipped, rel)
		}
	}
	return plan, nil
}

func (s *store) contains(commit, path string) bool {
	_, err := s.line("cat-file", "-e", commit+":"+path)
	return err == nil
}

func (s *store) checkoutPaths(commit string, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	scratch, err := os.MkdirTemp(s.path, "restore-select-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	spec := filepath.Join(scratch, "pathspec")
	var data strings.Builder
	for _, path := range paths {
		data.WriteString(path)
		data.WriteByte(0)
	}
	if err := os.WriteFile(spec, []byte(data.String()), 0600); err != nil {
		return err
	}
	_, err = s.gitEnv(withEnv(s.env, map[string]string{"GIT_LITERAL_PATHSPECS": "1"}), nil, "checkout", commit, "--pathspec-from-file="+spec, "--pathspec-file-nul")
	return err
}

func (m *Manager) Restore(ref, file string, safe bool) Restore {
	result := Restore{}
	err := m.locked(false, func(s *store) error {
		if file != "" {
			if err := m.validateFile(file); err != nil {
				return err
			}
		}
		rows := s.list(false)
		snapshot, err := resolve(rows, ref)
		if err != nil {
			return err
		}
		commit := snapshot.Hash
		if _, err = s.line("cat-file", "-t", commit); err != nil {
			return fmt.Errorf("Checkpoint '%s' not found", commit)
		}
		tree, err := s.line("ls-tree", "-r", "-z", commit)
		if err != nil {
			return fmt.Errorf("Could not inspect checkpoint: %w", err)
		}
		nested := gitlinkPaths(tree)
		var selected []string
		if len(nested) > 0 {
			blocked := nested
			if file != "" {
				blocked = intersectsNested(file, nested)
				if len(blocked) == 0 {
					selected, blocked, err = s.selected(file, commit)
					if err != nil {
						return err
					}
				}
			}
			if len(blocked) > 0 {
				result.NestedRepos = blocked
				return fmt.Errorf("Checkpoint contains nested git repositories that were not captured (%s); rollback was not performed", strings.Join(blocked, ", "))
			}
		} else if file != "" {
			selected, _, err = s.selected(file, commit)
			if err != nil {
				return err
			}
		}

		var plan restorePlan
		usePlan := safe && file == ""
		if usePlan {
			plan, err = s.safePlan(commit)
			if err != nil {
				return err
			}
			result.SkippedUserEdits = plan.skipped
			usePlan = plan.ledgered && len(plan.paths)+len(plan.skipped) > 0
			if plan.ledgered && len(plan.paths) == 0 && len(plan.skipped) > 0 {
				result.Success = true
				result.RestoredTo = commit[:8]
				result.Reason = "nothing to restore (all changed files were user-edited)"
				result.Directory = m.Dir
				result.RestoredFiles = []string{}
				result.SkippedOversize = []string{}
				return nil
			}
		}
		// Validate every selected destination before creating the rollback
		// snapshot or deleting an agent-created file. A refusal must leave
		// the working tree untouched.
		var checkout []string
		for _, rel := range plan.paths {
			if s.contains(commit, rel) {
				checkout = append(checkout, rel)
				continue
			}
			if err := m.validateFile(rel); err != nil {
				return err
			}
		}
		if err := m.validateSelected(checkout); err != nil {
			return err
		}
		_, err = s.take(fmt.Sprintf("pre-rollback snapshot (restoring to %.8s)", commit))
		if err != nil {
			return err
		}

		switch {
		case usePlan:
			var checkout, deletes []string
			for _, rel := range plan.paths {
				if s.contains(commit, rel) {
					checkout = append(checkout, rel)
					continue
				}
				path := filepath.Join(s.Dir, rel)
				if st, statErr := os.Stat(path); statErr == nil && s.MaxFile > 0 && st.Size() > s.MaxFile {
					result.SkippedOversize = append(result.SkippedOversize, rel)
					continue
				}
				if err := m.validateFile(rel); err != nil {
					return err
				}
				if st, statErr := os.Lstat(path); statErr == nil && st.Mode()&os.ModeSymlink != 0 {
					result.FailedDeletes = append(result.FailedDeletes, rel)
					continue
				}
				err := os.Remove(path)
				if err != nil && !os.IsNotExist(err) {
					st, statErr := os.Lstat(path)
					if statErr == nil && st.Mode().IsRegular() {
						result.FailedDeletes = append(result.FailedDeletes, rel)
						continue
					}
				}
				deletes = append(deletes, rel)
			}
			if err = s.checkoutPaths(commit, checkout); err != nil {
				return fmt.Errorf("Restore failed: %w", err)
			}
			result.RestoredFiles = slices.Concat(checkout, deletes)
			result.SkippedOversize = append([]string{}, result.SkippedOversize...)
			result.FailedDeletes = append([]string{}, result.FailedDeletes...)
		case file != "":
			// A concrete file cannot have been deleted from the checkpoint,
			// but a symlink to another project must never be followed.
			if err := m.validateSelected(selected); err != nil {
				return err
			}
			if err = s.checkoutPaths(commit, selected); err != nil {
				return fmt.Errorf("Restore failed: %w", err)
			}
		default:
			if _, err = s.line("checkout", commit, "--", "."); err != nil {
				return fmt.Errorf("Restore failed: %w", err)
			}
		}
		result.Success = true
		result.RestoredTo = commit[:8]
		result.Reason, _ = s.line("log", "--format=%s", "-1", commit)
		result.Directory = m.Dir
		if file != "" {
			result.File = file
		}
		return nil
	})
	if err != nil {
		result.Success = false
		result.Error = err.Error()
	}
	return result
}

func (m *Manager) validateSelected(paths []string) error {
	for _, rel := range paths {
		if err := m.validateFile(rel); err != nil {
			return err
		}
		if st, err := os.Lstat(filepath.Join(m.Dir, rel)); err == nil {
			if st.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("Restore target is a symlink: %s", rel)
			}
			if !st.Mode().IsRegular() {
				return fmt.Errorf("Restore target is not a regular file: %s", rel)
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
