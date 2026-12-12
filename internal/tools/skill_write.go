package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

// Write via a sibling temporary file and a confined rename. In particular,
// editing a hard-linked file must not alter a file outside this skill.
func replaceSkillText(dir, rel, text string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	mode := os.FileMode(0644)
	if st, statErr := root.Stat(rel); statErr == nil {
		if !st.Mode().IsRegular() {
			return fmt.Errorf("skill target is not a regular file")
		}
		mode = st.Mode().Perm()
	} else if !os.IsNotExist(statErr) {
		return statErr
	}
	if err := root.MkdirAll(filepath.Dir(rel), 0755); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(rel), ".hermes-skill-"+newProcID())
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = f.WriteString(text)
	if err == nil {
		err = f.Chmod(mode)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return root.Rename(tmp, rel)
}

func scanAgentSkillWrite(dir, rel, text string) string {
	blocked := func(err error) string {
		return "Security scan could not complete, so this skill was blocked: " + err.Error()
	}
	tmp, err := os.MkdirTemp("", "hermes-skill-scan-*")
	if err != nil {
		return blocked(err)
	}
	defer os.RemoveAll(tmp)
	staged := filepath.Join(tmp, filepath.Base(dir))
	if err := copyDir(dir, staged); err != nil {
		return blocked(err)
	}
	if err := replaceSkillText(staged, rel, text); err != nil {
		return blocked(err)
	}
	// Do not let the scanner read an outside file through a symlink.
	if err := filepath.Walk(staged, func(p string, st os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			if msg := validateWithinDir(p, staged); msg != "" {
				return fmt.Errorf("unsafe link in skill")
			}
		}
		return nil
	}); err != nil {
		return blocked(err)
	}
	result := skills.ScanSkill(staged, "agent-created", "agent-created")
	if allowed, reason := skills.ShouldAllowInstall(result, false); allowed != 1 {
		return "Security scan blocked this skill (" + reason + "):\n" + skills.FormatScanReport(result)
	}
	return ""
}

// Profile guard_agent_created is opt-in. Check the prospective tree before
// publication so a blocked write cannot be observed by another reader.
func writeGuardedSkill(dir, target, text string, env Env) string {
	base, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "Failed to resolve skill directory."
	}
	real, err := resolvePotentialPath(target)
	if err != nil || validateWithinDir(real, base) != "" {
		return "Path escapes allowed directory: " + target + " is not inside " + dir
	}
	rel, err := filepath.Rel(base, real)
	if err != nil {
		return err.Error()
	}
	if rel == "SKILL.md" {
		before, err := os.ReadFile(real)
		if msg := descriptionBudgetError(text, string(before), err == nil, env); msg != "" {
			return msg
		}
	}
	if cfg, err := config.LoadUser(filepath.Join(env.HermesHome, "config.yaml")); err == nil && cfg != nil {
		if opts, ok := cfg.M["skills"].(*pyval.Map); ok && opts != nil {
			switch strings.ToLower(strings.TrimSpace(fmt.Sprint(opts.M["guard_agent_created"]))) {
			case "true", "1", "on", "yes":
				if msg := scanAgentSkillWrite(base, rel, text); msg != "" {
					return msg
				}
			}
		}
	}
	if err := replaceSkillText(base, rel, text); err != nil {
		return "Failed to write " + rel + "."
	}
	return ""
}
