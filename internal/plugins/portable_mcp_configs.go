package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
)

// PortableMCPConfigs returns validated declarations from enabled packages.
// Never import plugin code or create data directories while listing servers.
func PortableMCPConfigs(dir string) (map[string]map[string]any, map[string]string) {
	out, owners := map[string]map[string]any{}, map[string]string{}
	sel, err := ReadSelection(dir)
	if err != nil {
		return out, owners
	}
	for _, e := range DiscoverAll(dir) {
		if e.Source == "entrypoint" || !isPortablePluginDir(e.Dir) || Status(e, sel.Enabled, sel.Disabled, nil, UserPluginsDir(dir)) != "enabled" {
			continue
		}
		file := filepath.Join(e.Dir, "mcp.json")
		info, err := os.Lstat(file)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 2<<20 || !underDir(e.Dir, file) {
			continue
		}
		data, err := os.ReadFile(file)
		var manifest map[string]any
		if err != nil || json.Unmarshal(data, &manifest) != nil || len(manifest) != 2 || manifest["$schema"] != agentMCPSchemaV1 {
			continue
		}
		decl, _ := manifest["mcpServers"].(map[string]any)
		keys := make([]string, 0, len(decl))
		for n := range decl {
			keys = append(keys, n)
		}
		sort.Strings(keys)
		for _, n := range keys {
			name := PortableMCPServerName(e.Key, n)
			if name == "" || owners[name] != "" {
				continue
			}
			raw, ok := decl[n].(map[string]any)
			if !ok {
				continue
			}
			switch raw["type"] {
			case "stdio":
				if validateStdioShape(e.Dir, raw) != nil {
					continue
				}
				expand := func(v any) string {
					return expandPortablePlaceholders(asString(v), e.Dir, filepath.Join(dir, "plugin-data", PortableDataNamespace(e.Key)))
				}
				raw["command"] = expand(raw["command"])
				args, _ := raw["args"].([]any)
				for i, arg := range args {
					args[i] = expand(arg)
				}
				env, _ := raw["env"].(map[string]any)
				for key, val := range env {
					env[key] = expand(val)
				}
			case "streamable-http":
				if validateStreamableHTTP(raw) != nil {
					continue
				}
			default:
				continue
			}
			delete(raw, "type")
			out[name], owners[name] = raw, e.Key
		}
	}
	return out, owners
}
