package plugins

import (
	"fmt"
	"regexp"
	"strings"
)

// Official plugins_state.py constants / typography.
var (
	pluginSettingSegmentREFull = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	pluginStateKeyRE           = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)
)

// PluginSettingReservedRoots is official _PLUGIN_SETTING_RESERVED_ROOTS.
var PluginSettingReservedRoots = map[string]struct{}{
	"model": {}, "plugins": {}, "security": {}, "settings": {},
}

// PluginStateQuotaBytes is official _PLUGIN_STATE_QUOTA_BYTES (10 MiB).
const PluginStateQuotaBytes = 10 * 1024 * 1024

const (
	errPluginRelativeKeyType = "Expected a plugin-relative config key string"
	errPluginRelativeKey     = "Expected a plugin-relative config key such as 'endpoint' or " +
		"'retry.policy'; global, cross-plugin, and traversal paths are forbidden"
	errPluginStateKey = "Plugin state keys must be 1-128 characters using letters, " +
		"numbers, '_', '-', '.', or ':' (without '..')"
)

// PluginRelativeSegments is official _plugin_relative_segments. Returns segments
// or an error with official ValueError typography. Read-only validation only.
func PluginRelativeSegments(key any) ([]string, error) {
	s, ok := key.(string)
	if !ok {
		return nil, fmt.Errorf("%s", errPluginRelativeKeyType)
	}
	segments := strings.Split(s, ".")
	invalid := s == "" || strings.ContainsAny(s, `/\`) ||
		func() bool {
			_, reserved := PluginSettingReservedRoots[strings.ToLower(segments[0])]
			return reserved
		}()
	if !invalid {
		for _, seg := range segments {
			if !pluginSettingSegmentREFull.MatchString(seg) {
				invalid = true
				break
			}
		}
	}
	if invalid {
		return nil, fmt.Errorf("%s", errPluginRelativeKey)
	}
	return segments, nil
}

// NestedPluginValue is official _nested_plugin_value: walk segments; default on miss.
func NestedPluginValue(root any, segments []string, def any) any {
	current := root
	for _, segment := range segments {
		m, ok := current.(map[string]any)
		if !ok {
			return def
		}
		next, ok := m[segment]
		if !ok {
			return def
		}
		current = next
	}
	return current
}

// NestedPluginMapping is official _nested_plugin_mapping: wrap value outermost-first.
func NestedPluginMapping(segments []string, value any) map[string]any {
	var nested any = value
	for i := len(segments) - 1; i >= 0; i-- {
		nested = map[string]any{segments[i]: nested}
	}
	if m, ok := nested.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

// PluginSettingsEntry is official _plugin_settings_entry over a fixture config map.
func PluginSettingsEntry(config map[string]any, pluginID string) map[string]any {
	entry := NestedPluginValue(config, []string{"plugins", "entries", pluginID}, nil)
	if m, ok := entry.(map[string]any); ok {
		return m
	}
	return nil
}

// ValidatePluginStateKey is official PluginState._validate_key typography.
// Returns "" when valid, else the official ValueError message.
func ValidatePluginStateKey(key any) string {
	s, ok := key.(string)
	if !ok || !pluginStateKeyRE.MatchString(s) || strings.Contains(s, "..") {
		return errPluginStateKey
	}
	return ""
}

// PluginDataNamespaceName is official _plugin_data_namespace: naming only
// (no mkdir PLUGIN_DATA / no home probe). Portable agent-plugin-* kept when valid.
func PluginDataNamespaceName(pluginID, dataNamespace string) string {
	candidate := dataNamespace
	if candidate == "" {
		candidate = pluginID
	}
	portable := dataNamespace != "" && strings.HasPrefix(candidate, "agent-plugin-")
	if portable {
		if matched, _ := regexp.MatchString(`^[A-Za-z0-9][A-Za-z0-9_-]{0,191}$`, candidate); matched {
			return candidate
		}
	}
	return PortableDataNamespace(candidate)
}
