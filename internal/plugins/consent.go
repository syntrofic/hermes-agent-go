package plugins

import (
	"path/filepath"
	"sort"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// DeclaredCapabilitiesFor is official _declared_capabilities_for_key: the normalized
// capabilities: declaration of the installed or bundled plugin *key* (nil when unknown or
// undeclared). Entry-point plugins are not discovered by hermes-agent-go (D10).
func DeclaredCapabilitiesFor(home, key string) []string {
	e := FindUser(home, key)
	if e == nil || e.Source == "entrypoint" || e.Dir == "" {
		return nil
	}
	var manifest map[string]any
	if p := nativeManifestFile(e.Dir); p != "" {
		manifest = loadYAMLManifest(p)
	} else if m, ok := loadJSONManifest(filepath.Join(e.Dir, "plugin.json")); ok {
		manifest = m
	}
	if manifest == nil {
		return nil
	}
	return ParseDeclaredCapabilities(manifest["capabilities"])
}

// PluginEntryConfig is official _plugin_entry: plugins.entries.<id> of home/config.yaml as a
// plain map (empty when absent).
func PluginEntryConfig(home, pluginID string) map[string]any {
	user, err := config.LoadUser(filepath.Join(home, "config.yaml"))
	if err != nil {
		return map[string]any{}
	}
	m, _ := plainOf(user).(map[string]any)
	for _, k := range []string{"plugins", "entries", pluginID} {
		m, _ = m[k].(map[string]any)
	}
	if m == nil {
		return map[string]any{}
	}
	return m
}

func plainOf(v any) any {
	switch t := v.(type) {
	case *pyval.Map:
		out := map[string]any{}
		for _, k := range t.Keys {
			out[k] = plainOf(t.M[k])
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = plainOf(x)
		}
		return out
	}
	return v
}

// RecordConsent is official plugin_capabilities.record_consent: granted_capabilities becomes the
// sorted union with prior grants, capabilities_consent records the declared set's hash and a UTC
// timestamp, and every grant with a legacy gate mirrors into it (allow_* = true); written
// through load_config/save_config.
func RecordConsent(home, pluginID string, granted, declared []string) error {
	path := filepath.Join(home, "config.yaml")
	cfg, err := config.LoadForSave(path)
	if err != nil {
		return err
	}
	entry := childMap(childMap(childMap(cfg, "plugins"), "entries"), pluginID)
	var merged []string
	if prev, ok := entry.M[GrantedCapabilitiesKey].([]any); ok {
		for _, p := range prev {
			if s, ok := p.(string); ok {
				merged = append(merged, s)
			}
		}
	}
	merged = append(merged, granted...)
	seen := map[string]bool{}
	var list []string
	for _, c := range knownCapabilities(merged) {
		if !seen[c] {
			seen[c] = true
			list = append(list, c)
		}
	}
	sort.Strings(list)
	anyList := make([]any, len(list))
	for i, c := range list {
		anyList[i] = c
	}
	entry.Set(GrantedCapabilitiesKey, anyList)
	consent := pyval.NewMap()
	consent.Set("hash", CapabilitySetHash(knownCapabilities(declared)))
	consent.Set("granted_at", time.Now().UTC().Format("2006-01-02T15:04:05+00:00"))
	entry.Set(CapabilitiesConsentKey, consent)
	for _, c := range list {
		lp := CapabilityLegacyPath(c)
		if len(lp) == 0 {
			continue
		}
		node := entry
		for _, part := range lp[:len(lp)-1] {
			node = childMap(node, part)
		}
		node.Set(lp[len(lp)-1], true)
	}
	return config.SaveConfig(path, cfg)
}
