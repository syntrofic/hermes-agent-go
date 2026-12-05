package plugins

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Official Agent Plugins v1 top-level / author fields.
var (
	pluginFields = map[string]bool{
		"$schema": true, "name": true, "version": true, "description": true,
		"author": true, "homepage": true, "repository": true, "license": true,
		"keywords": true, "extensions": true,
	}
	authorFields = map[string]bool{"name": true, "email": true, "url": true}
	pluginNameBodyRE = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?$`)
)

// pluginNameOK is official _PLUGIN_NAME_RE without RE2-forbidden lookaheads.
func pluginNameOK(name string) bool {
	if len(name) < 1 || len(name) > 64 {
		return false
	}
	if strings.Contains(name, "--") || strings.Contains(name, "..") {
		return false
	}
	return pluginNameBodyRE.MatchString(name)
}

// portableManifestDiagnostics returns nonfatal warnings (official AgentPluginDiagnostic
// "manifest: …") and optionally a fatal AgentPluginError message when $schema is v1.
func portableManifestDiagnostics(manifest map[string]any) (warnings []string, fatal string) {
	var unknown []string
	for k := range manifest {
		if !pluginFields[k] {
			unknown = append(unknown, k)
		}
	}
	sort.Strings(unknown)
	for _, field := range unknown {
		warnings = append(warnings, "manifest: ignored unknown top-level field: "+field)
	}

	schema := asString(manifest["$schema"])
	if schema == "" {
		// Soft portable without Agent Plugins schema (D174): warnings only.
		if ext, has := manifest["extensions"]; has && ext != nil {
			if _, ok := ext.(map[string]any); !ok {
				warnings = append(warnings, "manifest: ignored non-object extensions field")
			}
		}
		return warnings, ""
	}
	if schema != agentPluginSchemaV1 {
		return warnings, "plugin.json declares an unsupported or missing Agent Plugins schema"
	}

	name := asString(manifest["name"])
	if !pluginNameOK(name) {
		return warnings, "plugin.json name does not satisfy v1 constraints"
	}
	for _, field := range []string{"version", "description", "homepage", "repository", "license"} {
		if v, has := manifest[field]; has && v != nil {
			if _, ok := v.(string); !ok {
				return warnings, fmt.Sprintf("plugin.json %s must be a string", field)
			}
		}
	}
	if kw, has := manifest["keywords"]; has && kw != nil {
		list, ok := kw.([]any)
		if !ok || !allStrings(list) {
			return warnings, "plugin.json keywords must be an array of strings"
		}
	}
	if auth, has := manifest["author"]; has && auth != nil {
		m, ok := auth.(map[string]any)
		if !ok {
			return warnings, "plugin.json author must be an object"
		}
		for k, v := range m {
			if !authorFields[k] {
				return warnings, "plugin.json author may contain only string name, email, and url fields"
			}
			if _, ok := v.(string); !ok {
				return warnings, "plugin.json author may contain only string name, email, and url fields"
			}
		}
	}
	if ext, has := manifest["extensions"]; has && ext != nil {
		m, ok := ext.(map[string]any)
		if !ok {
			warnings = append(warnings, "manifest: ignored non-object extensions field")
		} else {
			for _, v := range m {
				if _, ok := v.(map[string]any); !ok {
					return warnings, "plugin.json extension namespace values must be objects"
				}
			}
		}
	}
	return warnings, ""
}

func allStrings(list []any) bool {
	for _, v := range list {
		if _, ok := v.(string); !ok {
			return false
		}
	}
	return true
}
