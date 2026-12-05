package plugins

import (
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// NameSet extracts a config list-valued key as a string set (empty on miss/non-list).
func NameSet(cfg *pyval.Map, section, key string) map[string]struct{} {
	out := map[string]struct{}{}
	if cfg == nil {
		return out
	}
	sec, ok := cfg.M[section].(*pyval.Map)
	if !ok {
		return out
	}
	v, ok := sec.Get(key)
	if !ok {
		return out
	}
	list, ok := v.([]any)
	if !ok {
		return out
	}
	for _, e := range list {
		if s, ok := e.(string); ok && s != "" {
			out[s] = struct{}{}
		}
	}
	return out
}

// ActiveNames is official _category_active_names: non-empty memory.provider only.
func ActiveNames(cfg *pyval.Map) map[string]struct{} {
	out := map[string]struct{}{}
	if cfg == nil {
		return out
	}
	mem, ok := cfg.M["memory"].(*pyval.Map)
	if !ok {
		return out
	}
	v, _ := mem.Get("provider")
	s, _ := v.(string)
	s = strings.TrimSpace(s)
	if s != "" {
		out[s] = struct{}{}
	}
	return out
}

// Identity is official plugin_identity: key, name (or key), plus left-core
// legacy bundled keys for catalog plugin key (legacy_plugin_keys).
func Identity(key, name string) map[string]struct{} {
	out := map[string]struct{}{}
	add := func(n string) {
		n = strings.TrimSpace(n)
		if n != "" {
			out[n] = struct{}{}
		}
	}
	add(key)
	if name != "" {
		add(name)
	} else {
		add(key)
	}
	for _, n := range LegacyPluginKeys(key) {
		add(n)
	}
	return out
}

func listed(identity, entries map[string]struct{}) bool {
	for n := range identity {
		if _, ok := entries[n]; ok {
			return true
		}
	}
	return false
}

func intersects(a, b map[string]struct{}) bool {
	for n := range a {
		if _, ok := b[n]; ok {
			return true
		}
	}
	return false
}

// Status is official _plugin_status for one entry (disabled > enabled/active > default_on > not enabled).
func Status(e Entry, enabled, disabled, active map[string]struct{}, pluginsRoot string) string {
	id := Identity(e.Key, e.Name)
	if listed(id, disabled) {
		return "disabled"
	}
	if listed(id, enabled) || intersects(id, active) {
		return "enabled"
	}
	if defaultOn(e, pluginsRoot) {
		return "enabled"
	}
	return "not enabled"
}

// defaultOn mirrors official _default_on (bundled backend/platform/model-provider
// kinds; user model-provider under plugins root or model-providers/). Entry-point
// path slots are never directories → false.
func defaultOn(e Entry, pluginsRoot string) bool {
	if e.Dir == "" || !IsPluginDir(e.Dir) {
		return false
	}
	kind := KindOf(e.Dir)
	if e.Source == "bundled" {
		return kind == "model-provider" || kind == "backend" || kind == "platform"
	}
	base := filepath.Base(e.Dir)
	if strings.HasPrefix(base, "_") || strings.HasPrefix(base, ".") {
		return false
	}
	parent := filepath.Clean(filepath.Dir(e.Dir))
	root := filepath.Clean(pluginsRoot)
	mp := filepath.Clean(filepath.Join(root, "model-providers"))
	if parent != root && parent != mp {
		return false
	}
	return kind == "model-provider"
}
