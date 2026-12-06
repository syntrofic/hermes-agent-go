package plugins

import (
	"os"
	"path/filepath"
	"strings"
)

// DesktopSourceDir is official desktop_source: package root or desktop/ when plugin.js exists.
func DesktopSourceDir(tree string) string {
	for _, source := range []string{tree, filepath.Join(tree, "desktop")} {
		if st, err := os.Stat(filepath.Join(source, "plugin.js")); err == nil && st.Mode().IsRegular() {
			return source
		}
	}
	return ""
}

// DesktopSurfaceSet is official _desktop_surface: relative plugin.js path set.
func DesktopSurfaceSet(tree string) map[string]struct{} {
	source := DesktopSourceDir(tree)
	if source == "" {
		return map[string]struct{}{}
	}
	rel, err := filepath.Rel(tree, filepath.Join(source, "plugin.js"))
	if err != nil {
		return map[string]struct{}{}
	}
	return StringSet(filepath.ToSlash(rel))
}

func manifestStringSet(manifest map[string]any, keys ...string) map[string]struct{} {
	for _, k := range keys {
		raw := manifest[k]
		if raw == nil {
			continue
		}
		items := stringList(raw)
		if items == nil {
			// also accept numeric-ish via stringList only strings; try []any ints
			if arr, ok := raw.([]any); ok {
				out := map[string]struct{}{}
				for _, x := range arr {
					switch t := x.(type) {
					case string:
						t = strings.TrimSpace(t)
						if t != "" {
							out[t] = struct{}{}
						}
					case int, int64, float64:
						out[strings.TrimSpace(asString(t))] = struct{}{}
					}
				}
				if len(out) > 0 {
					return out
				}
			}
			continue
		}
		return StringSet(items...)
	}
	return map[string]struct{}{}
}

// PluginSurface is official plugin_surface over a manifest + tree.
func PluginSurface(manifest map[string]any, tree string) map[string]map[string]struct{} {
	if manifest == nil {
		manifest = map[string]any{}
	}
	caps := ParseDeclaredCapabilities(manifest["capabilities"])
	oauth := OAuthSurface(manifest)
	return map[string]map[string]struct{}{
		"capabilities":        StringSet(caps...),
		"tools":               manifestStringSet(manifest, "provides_tools"),
		"hooks":               manifestStringSet(manifest, "provides_hooks", "hooks"),
		"python_dependencies": manifestStringSet(manifest, "python_dependencies"),
		"requires_auth":       manifestStringSet(manifest, "requires_auth"),
		"oauth":               StringSet(oauth...),
		"desktop":             DesktopSurfaceSet(tree),
	}
}

// LoadPluginManifestMap loads native YAML or portable JSON for a plugin dir.
func LoadPluginManifestMap(dir string) map[string]any {
	return loadManifestMap(dir)
}
