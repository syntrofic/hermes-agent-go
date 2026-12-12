package curator

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// LedgerActor binds an explicit actor for mutations in this goroutine
// (hermes_cli.curator._as_user sets "user"; apply_automatic_transitions sets "curator").
var LedgerActor string

// relocate is _relocate: move src→dest, update suppression + state, ledger the mutation.
func relocate(src, dest, skillName, action string, completePackage bool) (bool, string) {
	var before []blobItem
	if ledgerEnabled() {
		before = CaptureBefore(src, completePackage, skillName)
	}
	if err := os.Rename(src, dest); err != nil {
		if err := moveAcrossDevices(src, dest); err != nil {
			return false, fmt.Sprintf("failed to %s: %v", action, err)
		}
	}
	archiving := action == "archive"
	if archiving {
		_ = os.Chtimes(dest, time.Now(), time.Now())
	}
	if !archiving || IsBundled(skillName) {
		toggleSuppressedName(skillName, archiving)
	}
	if archiving {
		SetState(skillName, StateArchived)
	} else {
		SetState(skillName, StateActive)
	}
	if ledgerEnabled() {
		_ = RecordMutation(action, skillName, before, dest)
	}
	return true, fmt.Sprintf("%sd to %s", action, dest)
}

func moveAcrossDevices(src, dest string) error {
	if err := copyTree(src, dest); err != nil {
		os.RemoveAll(dest)
		return err
	}
	return os.RemoveAll(src)
}

func copyTree(src, dest string) error {
	return filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dest, rel)
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		}
		if info.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, info.Mode().Perm())
	})
}

// ArchiveSkill is archive_skill.
func ArchiveSkill(name string) (bool, string) {
	dir := findSkillDir(name)
	if dir == "" && findExternalSkillDir(name) != "" {
		return false, externalReadOnlyMessage(name)
	}
	if !IsCurationEligible(name, dir) {
		switch {
		case IsProtectedBuiltin(name):
			return false, fmt.Sprintf("skill '%s' is a protected built-in; it backs load-bearing UX and is never archived or consolidated", name)
		case IsHubInstalled(name):
			return false, fmt.Sprintf("skill '%s' is hub-installed; never archive", name)
		}
		return false, fmt.Sprintf("skill '%s' is a bundled built-in; enable curator.prune_builtins to allow pruning it", name)
	}
	if dir == "" {
		return false, fmt.Sprintf("skill '%s' not found", name)
	}
	if isExternalSkillPath(dir) {
		return false, externalReadOnlyMessage(name)
	}
	dest := filepath.Join(archiveDir(), name)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return false, fmt.Sprintf("failed to create archive dir: %v", err)
	}
	if exists(dest) {
		suffix := Now().UTC().Format("20060102150405")
		dest = filepath.Join(archiveDir(), filepath.Base(dir)+"-"+suffix)
	}
	return relocate(dir, dest, name, "archive", true)
}

// RestoreSkill is restore_skill.
func RestoreSkill(name string) (bool, string) {
	if IsHubInstalled(name) {
		return false, fmt.Sprintf("skill '%s' is now hub-installed; restore would shadow the upstream version", name)
	}
	if IsBundled(name) && !pruneBuiltinsEnabled() {
		return false, fmt.Sprintf("skill '%s' is now bundled; restore would shadow the upstream version", name)
	}
	root := archiveDir()
	if !exists(root) {
		return false, "no archive directory"
	}
	var dirs []string
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err == nil && info.IsDir() && p != root {
			dirs = append(dirs, p)
		}
		return nil
	})
	prefix := name + "-"
	var candidates []string
	for _, p := range dirs {
		if filepath.Base(p) == name {
			candidates = append(candidates, p)
		}
	}
	if len(candidates) == 0 {
		var stamped []string
		for _, p := range dirs {
			base := filepath.Base(p)
			if strings.HasPrefix(base, prefix) && len(base)-len(prefix) == 14 {
				suffix := base[len(prefix):]
				if isDigits(suffix) {
					stamped = append(stamped, p)
				}
			}
		}
		sort.Sort(sort.Reverse(sort.StringSlice(stamped)))
		candidates = stamped
	}
	if len(candidates) == 0 {
		for _, p := range dirs {
			md := filepath.Join(p, "SKILL.md")
			if isFile(md) && readSkillName(md, filepath.Base(p)) == name {
				candidates = append(candidates, p)
			}
		}
	}
	if len(candidates) == 0 {
		return false, fmt.Sprintf("skill '%s' not found in archive", name)
	}
	dest := filepath.Join(skillsDir(), name)
	if exists(dest) {
		return false, fmt.Sprintf("destination already exists: %s", dest)
	}
	return relocate(candidates[0], dest, name, "restore", false)
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}
