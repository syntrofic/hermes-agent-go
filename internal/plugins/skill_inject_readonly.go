package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// skillNamespaceRE mirrors agent.skill_utils._NAMESPACE_RE.
var skillNamespaceRE = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// ValidateSkillName is the name-admission half of register_skill (no register).
// Returns official ValueError text or "".
func ValidateSkillName(name, pluginName string) string {
	if strings.Contains(name, ":") {
		return fmt.Sprintf(
			"Skill name '%s' must not contain ':' (the namespace is derived from the plugin name '%s' automatically).",
			name, pluginName)
	}
	if name == "" || !skillNamespaceRE.MatchString(name) {
		return fmt.Sprintf("Invalid skill name '%s'. Must match [a-zA-Z0-9_-]+.", name)
	}
	return ""
}

// SkillQualifiedName builds '<namespace>:<name>' using portable slug when portable.
func SkillQualifiedName(pluginName string, portable bool, bareName string) string {
	ns := pluginName
	if portable {
		ns = PortableSlug(pluginName)
	}
	return ns + ":" + bareName
}

// MissingSkillMDError is official FileNotFoundError typography for SKILL.md.
// Fixture/TESTONLY paths only; path-escape refusals must not echo untrusted paths.
func MissingSkillMDError(path string) string {
	return fmt.Sprintf("SKILL.md not found at %s", path)
}

// RequireSkillMD returns "" when path exists as a file, else MissingSkillMDError.
func RequireSkillMD(path string) string {
	path = strings.TrimSpace(path)
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return MissingSkillMDError(path)
	}
	return ""
}

// SkillAlreadyRegisteredError is the portable/clash ValueError typography.
func SkillAlreadyRegisteredError(qualified, existingPluginKey string) string {
	return fmt.Sprintf("Plugin skill '%s' is already registered by plugin '%s'",
		qualified, existingPluginKey)
}

// SkillClashRefused is the ownership half of register_skill clash logic.
// Refuse when existing is set and (new is portable OR existing.portable with
// different plugin_key). Does not register.
func SkillClashRefused(newPortable bool, existing map[string]any, newPluginKey string) bool {
	if existing == nil {
		return false
	}
	if newPortable {
		return true
	}
	exPortable, _ := existing["portable"].(bool)
	exKey, _ := existing["plugin_key"].(string)
	return exPortable && exKey != newPluginKey
}

// PluginSkillOwners is official plugin_skill_owners over a fixture skill entry.
func PluginSkillOwners(qualified string, entry map[string]any) map[string]struct{} {
	owners := map[string]struct{}{}
	if entry != nil {
		for _, k := range []string{"plugin_key", "plugin_name"} {
			if v, ok := entry[k].(string); ok && v != "" {
				owners[v] = struct{}{}
			}
		}
	}
	if len(owners) == 0 {
		prefix, _, _ := strings.Cut(qualified, ":")
		owners[prefix] = struct{}{}
	}
	return owners
}

// InjectMessage warnings (plugins_injection) — typography only; no inject.

func InjectMessageBothTargetsWarning() string {
	return "inject_message: pass session_key or origin, not both"
}

func InjectMessageKeylessNeedsSessionWarning() string {
	return "inject_message: gateway mode requires an existing session_key or an origin"
}

func InjectMessageOriginShapeWarning() string {
	return "inject_message: origin must be a mapping in the SessionSource.to_dict() shape"
}

func InjectMessageNoGatewayWarning() string {
	return "inject_message: no live gateway is available"
}

func InjectMessageGatewayDeniedWarning(pluginID string) string {
	return fmt.Sprintf(
		"inject_message: gateway injection denied for plugin %s; set "+
			"plugins.entries.%s.allow_gateway_injection: true to allow it",
		pluginID, pluginID)
}

// SkillMDPathUnder joins pluginDir/SKILL.md for fixture RequireSkillMD checks.
func SkillMDPathUnder(pluginDir string) string {
	return filepath.Join(pluginDir, "SKILL.md")
}
