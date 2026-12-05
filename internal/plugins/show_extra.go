package plugins

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// ShowExtra holds optional show lines after Key (official order: Runs in,
// Sign-in, Emits, Listens, Settings). Empty strings omit the line.
type ShowExtra struct {
	RunsIn   string
	SignIn   string
	Settings string
}

var (
	pluginSettingSegmentRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	pluginSettingReserved  = map[string]bool{
		"model": true, "plugins": true, "security": true, "settings": true,
	}
	envNameCleanRE = regexp.MustCompile(`[^A-Z0-9]+`)
)

// DeclaredAuthProviders is official declared_auth_providers (requires_auth list).
func DeclaredAuthProviders(m map[string]any) []string {
	if m == nil {
		return nil
	}
	return stringList(m["requires_auth"])
}

// FormatSignInLine is official non-TTY Sign-in from requires_auth only.
// OAuth client notices (hermes auth add …) stay leftover — no OAuth/login.
func FormatSignInLine(providers []string) string {
	if len(providers) == 0 {
		return ""
	}
	return "Sign-in: Uses your sign-in for: " + strings.Join(providers, ", ") +
		" (Hermes sends the requests; the plugin never receives the token)"
}

// FormatSettingsLine is official non-TTY Settings count (no values, no secrets).
func FormatSettingsLine(count int, pluginName string) string {
	if count <= 0 {
		return ""
	}
	return fmt.Sprintf("Settings: %d — edit with hermes plugins config %s", count, pluginName)
}

// CountSettingsFields counts config_schema keys + requires_env entries that
// collect_fields would show, without reading .env or config values (secrets
// never loaded). Portable plugin.json hermes extension schema is included.
func CountSettingsFields(pluginID, pluginDir string) int {
	m := loadManifestMap(pluginDir)
	schema := configSchemaFromManifest(pluginDir, m)
	count := 0
	declaredEnv := map[string]struct{}{}
	for key, spec := range schema {
		if !validPluginSettingKey(key) {
			continue
		}
		count++
		if isSecretSpec(spec) {
			env := secretEnvName(pluginID, key, spec)
			if env != "" {
				declaredEnv[env] = struct{}{}
			}
		}
	}
	for _, name := range requiresEnvNames(m) {
		if _, ok := declaredEnv[name]; ok {
			continue
		}
		count++
	}
	return count
}

func loadManifestMap(dir string) map[string]any {
	if p := nativeManifestFile(dir); p != "" {
		return loadYAMLManifest(p)
	}
	if hasPortableManifest(dir) {
		m, ok := loadJSONManifest(filepath.Join(dir, "plugin.json"))
		if ok {
			return m
		}
	}
	return map[string]any{}
}

func configSchemaFromManifest(dir string, m map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	raw, _ := m["config_schema"]
	if raw == nil && nativeManifestFile(dir) == "" {
		// portable: extensions.com.nousresearch.hermes.config_schema
		raw = portableHermesConfigSchema(m)
	}
	top, ok := raw.(map[string]any)
	if !ok {
		// yaml may give map[any]any already converted by asStringKeyedMap
		return out
	}
	for k, v := range top {
		spec, ok := v.(map[string]any)
		if !ok {
			continue
		}
		out[k] = spec
	}
	return out
}

func portableHermesConfigSchema(m map[string]any) any {
	ext, _ := m["extensions"].(map[string]any)
	if ext == nil {
		return nil
	}
	hermes, _ := ext["com.nousresearch.hermes"].(map[string]any)
	if hermes == nil {
		return nil
	}
	return hermes["config_schema"]
}

func validPluginSettingKey(key string) bool {
	if key == "" || strings.ContainsAny(key, `/\`) {
		return false
	}
	segs := strings.Split(key, ".")
	if pluginSettingReserved[strings.ToLower(segs[0])] {
		return false
	}
	for _, s := range segs {
		if !pluginSettingSegmentRE.MatchString(s) {
			return false
		}
	}
	return true
}

func isSecretSpec(spec map[string]any) bool {
	if b, ok := spec["secret"].(bool); ok && b {
		return true
	}
	t, _ := spec["type"].(string)
	return strings.EqualFold(strings.TrimSpace(t), "secret")
}

func secretEnvName(pluginID, key string, spec map[string]any) string {
	if declared, ok := spec["env"].(string); ok {
		declared = strings.TrimSpace(declared)
		if declared != "" {
			return declared
		}
	}
	raw := strings.ToUpper(pluginID + "_" + key)
	return strings.Trim(envNameCleanRE.ReplaceAllString(raw, "_"), "_")
}

func requiresEnvNames(m map[string]any) []string {
	raw, ok := m["requires_env"]
	if !ok || raw == nil {
		return nil
	}
	var out []string
	switch xs := raw.(type) {
	case []any:
		for _, e := range xs {
			switch v := e.(type) {
			case string:
				if strings.TrimSpace(v) != "" {
					out = append(out, v)
				}
			case map[string]any:
				if name, ok := v["name"].(string); ok && strings.TrimSpace(name) != "" {
					out = append(out, name)
				}
			}
		}
	}
	return out
}
