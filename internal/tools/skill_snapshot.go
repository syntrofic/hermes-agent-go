package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// A batch snapshots each existing skill before any mutation. If recovery
// fails, keep the original snapshot for manual repair.
type skillSnapshot struct {
	name, dir, backup string
	adopted, created  bool
	written           []string
}

func snapshotSkills(ops []map[string]any, names []string, env Env) (map[string]*skillSnapshot, string, error) {
	base, err := os.MkdirTemp("", "hermes-skill-batch-*")
	if err != nil {
		return nil, "", err
	}
	snapshots := map[string]*skillSnapshot{}
	for i, name := range names {
		if snapshots[name] != nil {
			continue
		}
		s := &skillSnapshot{name: name}
		snapshots[name] = s
		if loc := findSkill(env, name); loc != nil {
			s.dir = loc.Dir
			s.backup = filepath.Join(base, fmt.Sprint(i))
			if err := copyDir(s.dir, s.backup); err != nil {
				os.RemoveAll(base)
				return nil, "", fmt.Errorf("Could not snapshot '%s' for atomic batch: %w", name, err)
			}
		} else if ops[i]["action"] == "create" && validateSkillName(name) == "" {
			s.dir = resolveNewSkillDir(env, name, argString(ops[i], "category", ""))
			s.adopted = dirExists(s.dir)
		}
	}
	return snapshots, base, nil
}

func (s *skillSnapshot) restore() error {
	if s.dir == "" {
		return nil
	}
	if s.created {
		if !s.adopted {
			return os.RemoveAll(s.dir)
		}
		// In a pre-existing directory remove only our writes. Any unrelated
		// file arriving during the batch must survive the rollback.
		for _, name := range append(s.written, "SKILL.md") {
			target := filepath.Join(s.dir, name)
			if err := validateWithinDir(target, s.dir); err != "" {
				return fmt.Errorf("%s", err)
			}
			if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
				return err
			}
			for dir := filepath.Dir(target); dir != s.dir && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
				if os.Remove(dir) != nil {
					break
				}
			}
		}
		_ = os.Remove(s.dir)
		return nil
	}
	if s.backup == "" {
		return nil
	}
	// Prepare the replacement beside the target. A failed copy cannot
	// destroy the only remaining version of the directory.
	aside, err := os.MkdirTemp(filepath.Dir(s.dir), ".hermes-rollback-*")
	if err != nil {
		return err
	}
	clean := true
	defer func() {
		if clean {
			_ = os.RemoveAll(aside)
		}
	}()
	replacement := filepath.Join(aside, "new")
	broken := filepath.Join(aside, "old")
	if err := copyDir(s.backup, replacement); err != nil {
		return err
	}
	existing := dirExists(s.dir)
	if existing {
		if err := os.Rename(s.dir, broken); err != nil {
			return err
		}
	}
	if err := os.Rename(replacement, s.dir); err != nil {
		if existing && os.Rename(broken, s.dir) != nil {
			clean = false
		}
		return err
	}
	return nil
}

func rollbackSkills(snapshots map[string]*skillSnapshot, applied []string) (string, bool) {
	var failures []string
	seen := map[string]bool{}
	for i := len(applied) - 1; i >= 0; i-- {
		name := applied[i]
		if seen[name] {
			continue
		}
		seen[name] = true
		s := snapshots[name]
		if err := s.restore(); err != nil {
			note := fmt.Sprintf("ROLLBACK FAILED for '%s' (%v)", name, err)
			if s.backup != "" {
				note += "; snapshot preserved at '" + s.backup + "'"
			}
			failures = append(failures, note)
		}
	}
	if len(failures) > 0 {
		return strings.Join(failures, "; "), true
	}
	return "all touched skills rolled back", false
}
