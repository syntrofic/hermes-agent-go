package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"

	"gopkg.in/yaml.v3"
)

// PlatformSecretEnvSuffixes is official PLATFORM_SECRET_ENV_SUFFIXES.
var PlatformSecretEnvSuffixes = []string{"_TOKEN", "_SECRET", "_KEY", "_PASSWORD", "_JSON"}

// ManifestConfigSchema is official _manifest_config_schema for a plugin directory.
func ManifestConfigSchema(pluginDir string) map[string]any {
	schema, _ := ManifestConfigSchemaOrdered(pluginDir)
	return schema
}

// ManifestConfigSchemaOrdered returns the schema map and keys in manifest order
// (official dict insertion order from YAML / JSON).
func ManifestConfigSchemaOrdered(pluginDir string) (map[string]any, []string) {
	if pluginDir == "" {
		return map[string]any{}, nil
	}
	var raw any
	var order []string
	if p := nativeManifestFile(pluginDir); p != "" {
		raw, order = loadYAMLManifestSchemaOrder(p)
	} else if m, ok := loadJSONManifest(filepath.Join(pluginDir, "plugin.json")); ok {
		raw = portableHermesConfigSchema(m)
		if raw == nil {
			raw = m["config_schema"]
		}
	}
	top, ok := raw.(map[string]any)
	if !ok || top == nil {
		return map[string]any{}, nil
	}
	out := map[string]any{}
	var keys []string
	if len(order) > 0 {
		for _, k := range order {
			if spec, ok := top[k].(map[string]any); ok {
				out[k] = spec
				keys = append(keys, k)
			}
		}
		for k, v := range top {
			if _, seen := out[k]; seen {
				continue
			}
			if spec, ok := v.(map[string]any); ok {
				out[k] = spec
				keys = append(keys, k)
			}
		}
		return out, keys
	}
	for k, v := range top {
		if spec, ok := v.(map[string]any); ok {
			out[k] = spec
			keys = append(keys, k)
		}
	}
	return out, keys
}

func loadYAMLManifestSchemaOrder(path string) (raw any, order []string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return map[string]any{}, nil
	}
	var root yaml.Node
	if err := yaml.Unmarshal(b, &root); err != nil {
		return loadYAMLManifest(path)["config_schema"], nil
	}
	doc := &root
	if root.Kind == yaml.DocumentNode && len(root.Content) > 0 {
		doc = root.Content[0]
	}
	if doc.Kind != yaml.MappingNode {
		return nil, nil
	}
	var schemaNode *yaml.Node
	for i := 0; i+1 < len(doc.Content); i += 2 {
		if doc.Content[i].Value == "config_schema" {
			schemaNode = doc.Content[i+1]
			break
		}
	}
	if schemaNode == nil || schemaNode.Kind != yaml.MappingNode {
		m := loadYAMLManifest(path)
		return m["config_schema"], nil
	}
	out := map[string]any{}
	for i := 0; i+1 < len(schemaNode.Content); i += 2 {
		k := schemaNode.Content[i].Value
		order = append(order, k)
		var v any
		_ = schemaNode.Content[i+1].Decode(&v)
		out[k] = asStringKeyedMap(v)
	}
	return out, order
}

// CollectConfigFields is official collect_fields: schema settings first, then requires_env
// (optional_env omitted: official _env_fields uses optional=False).
func CollectConfigFields(home, pluginID, pluginDir string) []map[string]any {
	schema, keyOrder := ManifestConfigSchemaOrdered(pluginDir)
	cfgPath := filepath.Join(home, "config.yaml")
	user, _ := config.LoadUser(cfgPath)
	current := map[string]any{}
	if user != nil {
		plain, _ := plainOf(user).(map[string]any)
		entry := PluginSettingsEntry(plain, pluginID)
		if s, ok := entry["settings"].(map[string]any); ok {
			current = s
		}
	}
	envHas := map[string]bool{}
	for _, f := range BuildSettingsFieldsOrdered(pluginID, schema, keyOrder, current, envHas) {
		if env, _ := f["env"].(string); env != "" {
			if _, ok := config.GetEnvValue(env); ok {
				envHas[env] = true
			}
		}
	}
	fields := BuildSettingsFieldsOrdered(pluginID, schema, keyOrder, current, envHas)
	for _, f := range fields {
		if t, _ := f["type"].(string); t == "secret" {
			f["masked"] = true
		}
		label, _ := f["label"].(string)
		key, _ := f["key"].(string)
		if label == key {
			f["label"] = HumanizeKey(key)
		}
	}
	declared := map[string]struct{}{}
	for _, f := range fields {
		if env, _ := f["env"].(string); env != "" {
			declared[env] = struct{}{}
		}
	}
	manifest := readPluginManifest(pluginDir)
	fields = append(fields, envFieldsFromManifest(manifest, declared)...)
	return fields
}

func envFieldsFromManifest(manifest map[string]any, declared map[string]struct{}) []map[string]any {
	var out []map[string]any
	for _, entry := range asListAny(manifest["requires_env"]) {
		name, isSecret, spec := platformEnvEntry(entry)
		if name == "" {
			continue
		}
		if _, ok := declared[name]; ok {
			continue
		}
		cur, has := config.GetEnvValue(name)
		field := map[string]any{
			"key": name, "type": "env", "label": name, "env": name,
			"description": asString(spec["description"]),
			"url":         asString(spec["url"]),
			"masked":      isSecret,
			"has_value":   has && cur != "",
			"value":       nil,
		}
		if !isSecret {
			field["value"] = cur
			if !has {
				field["value"] = nil
			}
		}
		out = append(out, field)
	}
	return out
}

func platformEnvEntry(entry any) (name string, isSecret bool, spec map[string]any) {
	switch e := entry.(type) {
	case string:
		name = e
		spec = map[string]any{"name": e}
	case map[string]any:
		spec = e
		name = asString(e["name"])
	default:
		return "", false, nil
	}
	if name == "" {
		return "", false, nil
	}
	if b, ok := spec["password"].(bool); ok {
		isSecret = b
	} else if b, ok := spec["secret"].(bool); ok && b {
		isSecret = true
	} else if _, set := spec["password"]; !set {
		up := strings.ToUpper(name)
		for _, suf := range PlatformSecretEnvSuffixes {
			if strings.HasSuffix(up, suf) {
				isSecret = true
				break
			}
		}
	}
	return name, isSecret, spec
}

func asListAny(v any) []any {
	switch t := v.(type) {
	case []any:
		return t
	case []string:
		out := make([]any, len(t))
		for i, s := range t {
			out[i] = s
		}
		return out
	}
	return nil
}

// FormatConfigFields is official print_fields (plain listing for non-TTY).
func FormatConfigFields(name, pluginID string, fields []map[string]any) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s settings:\n", name)
	for _, field := range fields {
		fmt.Fprintf(&b, "  %s\n", SettingsFieldRow(field))
		var where string
		if env, _ := field["env"].(string); env != "" {
			where = ".env " + env
		} else {
			key, _ := field["key"].(string)
			where = fmt.Sprintf("plugins.entries.%s.settings.%s", pluginID, key)
		}
		desc, _ := field["description"].(string)
		if strings.TrimSpace(desc) != "" {
			fmt.Fprintf(&b, "    %s — %s\n", where, desc)
		} else {
			fmt.Fprintf(&b, "    %s\n", where)
		}
	}
	fmt.Fprintf(&b, "Run `hermes plugins config %s` in a terminal to change them.\n", name)
	return b.String()
}

// FormatConfigNoSettings is the no-fields message.
func FormatConfigNoSettings(pname string) string {
	return fmt.Sprintf("%s has no settings to configure. Its README describes any setup it needs.\n", pname)
}

// SavePluginSettings is official save_plugin_settings for non-secret keys into
// plugins.entries.<id>.settings via SaveConfig. Returns written keys.
func SavePluginSettings(home, pluginID, pluginDir string, values map[string]any) ([]string, error) {
	schema := ManifestConfigSchema(pluginDir)
	path := filepath.Join(home, "config.yaml")
	cfg, err := config.LoadForSave(path)
	if err != nil {
		return nil, err
	}
	var written []string
	for key, value := range values {
		spec, ok := schema[key].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%q is not declared in the plugin's config_schema", key)
		}
		kind := settingsFieldType(spec)
		if kind == "secret" {
			return nil, fmt.Errorf("%q is a secret; it is stored in .env, not config.yaml", key)
		}
		segs, err := PluginRelativeSegments(key)
		if err != nil {
			return nil, err
		}
		entry := childMap(childMap(childMap(cfg, "plugins"), "entries"), pluginID)
		settings := childMap(entry, "settings")
		setNestedSegs(settings, segs, value)
		written = append(written, key)
	}
	if err := config.SaveConfig(path, cfg); err != nil {
		return nil, err
	}
	return written, nil
}

func setNestedSegs(m *pyval.Map, segs []string, value any) {
	cur := m
	for _, s := range segs[:len(segs)-1] {
		cur = childMap(cur, s)
	}
	cur.Set(segs[len(segs)-1], value)
}
