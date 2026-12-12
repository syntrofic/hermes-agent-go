package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// NormalizeBundlePath is official skills_hub_models._normalize_bundle_path.
func NormalizeBundlePath(v any, field string, allowNested bool) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("Unsafe %s: expected a string", field)
	}
	raw := pyStrip(s)
	if raw == "" {
		return "", fmt.Errorf("Unsafe %s: empty path", field)
	}
	norm := strings.ReplaceAll(raw, "\\", "/")
	var parts []string
	for _, p := range strings.Split(norm, "/") {
		if p != "" && p != "." {
			parts = append(parts, p)
		}
	}
	bad := strings.HasPrefix(norm, "/") || len(parts) == 0 || (!allowNested && len(parts) != 1)
	for _, p := range parts {
		if p == ".." || strings.Contains(p, ":") {
			bad = true
		}
	}
	if bad {
		return "", fmt.Errorf("Unsafe %s: %s", field, s)
	}
	return strings.Join(parts, "/"), nil
}

// ValidateSkillName is official _validate_skill_name.
func ValidateSkillName(name string) (string, error) {
	return NormalizeBundlePath(name, "skill name", false)
}

// NormalizeLockInstallPath is official _normalize_lock_install_path.
func NormalizeLockInstallPath(installPath any, skillName string) (string, error) {
	safe, err := ValidateSkillName(skillName)
	if err != nil {
		return "", err
	}
	norm, err := NormalizeBundlePath(installPath, "install path", true)
	if err != nil {
		return "", err
	}
	if parts := strings.Split(norm, "/"); parts[len(parts)-1] != safe {
		return "", fmt.Errorf("Unsafe install path: %s", pyval.Str(installPath))
	}
	return norm, nil
}

func isSymlink(p string) bool {
	st, err := os.Lstat(p)
	return err == nil && st.Mode()&os.ModeSymlink != 0
}

// ResolveLockInstallPath is official _resolve_lock_install_path.
func ResolveLockInstallPath(installPath any, skillName string) (string, error) {
	return defaultHub().ResolveLockInstallPath(installPath, skillName)
}
func (h ProfileHub) ResolveLockInstallPath(installPath any, skillName string) (string, error) {
	norm, err := NormalizeLockInstallPath(installPath, skillName)
	if err != nil {
		return "", err
	}
	target := h.Skills
	root := PyResolve(target)
	for _, part := range strings.Split(norm, "/") {
		target = filepath.Join(target, part)
		if isSymlink(target) {
			return "", fmt.Errorf("Unsafe install path: %s", pyval.Str(installPath))
		}
	}
	target = PyResolve(target)
	if target == root || !strings.HasPrefix(target, root+"/") {
		return "", fmt.Errorf("Unsafe install path: %s", pyval.Str(installPath))
	}
	return target, nil
}

// UninstallSkill is official skills_hub_install.uninstall_skill.
func UninstallSkill(name string) (bool, string) {
	lock := NewLockFile()
	e, ok := lock.Get(name)
	if !ok || len(e.M.Keys) == 0 {
		return false, fmt.Sprintf("'%s' is not a hub-installed skill (may be a builtin)", name)
	}
	ip, has := e.M.M["install_path"]
	if !has {
		ip = ""
	}
	target, err := ResolveLockInstallPath(ip, name)
	if err != nil {
		return false, fmt.Sprintf("Refusing to uninstall '%s': %v", name, err)
	}
	if exists(target) {
		os.RemoveAll(target)
	}
	lock.RecordUninstall(name)
	AppendAuditLog("UNINSTALL", name, pyval.Str(e.M.M["source"]), pyval.Str(e.M.M["trust_level"]), "n/a", "user_request")
	return true, fmt.Sprintf("Uninstalled '%s' from %s", name, pyval.Str(e.M.M["install_path"]))
}
