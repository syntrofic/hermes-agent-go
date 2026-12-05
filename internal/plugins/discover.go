// Package plugins implements a read-only subset of official hermes plugins
// discovery and list presentation under $HERMES_HOME/plugins.
//
// Manifest metadata only (plugin.yaml / plugin.yml / plugin.json). No plugin
// code is imported or executed; bundled trees, pip entry-point plugins,
// catalog/provenance fetches, and live discover_plugins stay leftover.
package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Entry is one discovered plugin row matching official
// (name, version, description, source, dir_path, key).
type Entry struct {
	Name        string
	Version     string
	Description string
	Source      string // "user" or "git"
	Dir         string
	Key         string
}

// skippedDir names official is_skipped_plugin_dir: dunder caches, foreign
// harness manifests, and install/update staging prefixes.
func skippedDir(name string) bool {
	if strings.HasPrefix(name, "__") && strings.HasSuffix(name, "__") {
		return true
	}
	switch name {
	case ".claude-plugin", ".codex-plugin", ".cursor-plugin", ".devin-plugin", ".kimi-plugin":
		return true
	}
	return strings.HasPrefix(name, ".install-") || strings.HasPrefix(name, ".update-")
}

// UserPluginsDir is $home/plugins (does not create the directory).
func UserPluginsDir(home string) string {
	return filepath.Join(home, "plugins")
}

// DiscoverUser scans home/plugins for native/portable manifests (depth 0 + one
// category recurse when a child has no manifest), matching official _scan_level
// for the user layer only. Symlink children that escape the plugins root are
// refused. Missing plugins dir → empty list (no mkdir).
func DiscoverUser(home string) []Entry {
	root := UserPluginsDir(home)
	seen := map[string]Entry{}
	scanLevel(root, root, "", 0, seen)
	out := make([]Entry, 0, len(seen))
	for _, e := range seen {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Key != out[j].Key {
			return out[i].Key < out[j].Key
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func scanLevel(pluginsRoot, base, prefix string, depth int, seen map[string]Entry) {
	st, err := os.Lstat(base)
	if err != nil || !st.IsDir() {
		return
	}
	ents, err := os.ReadDir(base)
	if err != nil {
		return
	}
	// ReadDir already returns sorted by name on most platforms; sort for stability.
	sort.Slice(ents, func(i, j int) bool { return ents[i].Name() < ents[j].Name() })
	for _, de := range ents {
		name := de.Name()
		if skippedDir(name) {
			continue
		}
		child := filepath.Join(base, name)
		info, err := os.Lstat(child)
		if err != nil {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := filepath.EvalSymlinks(child)
			if err != nil || !underDir(pluginsRoot, target) {
				continue
			}
			tst, err := os.Stat(target)
			if err != nil || !tst.IsDir() {
				continue
			}
		} else if !info.IsDir() {
			continue
		}
		mi := readManifestInfo(child, prefix)
		if mi == nil {
			if depth == 0 {
				nextPrefix := name
				if prefix != "" {
					nextPrefix = prefix + "/" + name
				}
				scanLevel(pluginsRoot, child, nextPrefix, 1, seen)
			}
			continue
		}
		src := "user"
		if _, err := os.Stat(filepath.Join(child, ".git")); err == nil {
			src = "git"
		}
		seen[mi.key] = Entry{
			Name:        mi.name,
			Version:     mi.version,
			Description: mi.description,
			Source:      src,
			Dir:         child,
			Key:         mi.key,
		}
	}
}

func underDir(root, path string) bool {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	pathAbs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	rootAbs = filepath.Clean(rootAbs)
	pathAbs = filepath.Clean(pathAbs)
	sep := string(os.PathSeparator)
	return pathAbs == rootAbs || strings.HasPrefix(pathAbs, rootAbs+sep)
}

type manifestInfo struct {
	name, version, description, key string
}

func readManifestInfo(dir, prefix string) *manifestInfo {
	if p := nativeManifestFile(dir); p != "" {
		m := loadYAMLManifest(p)
		name := dirName(dir)
		if v, ok := m["name"].(string); ok && strings.TrimSpace(v) != "" {
			name = v
		}
		key := name
		if prefix != "" {
			key = prefix + "/" + dirName(dir)
		}
		return &manifestInfo{
			name:        name,
			version:     asString(m["version"]),
			description: asString(m["description"]),
			key:         key,
		}
	}
	if !hasPortableManifest(dir) {
		return nil
	}
	m, ok := loadJSONManifest(filepath.Join(dir, "plugin.json"))
	if !ok {
		return nil
	}
	name, _ := m["name"].(string)
	if strings.TrimSpace(name) == "" {
		return nil
	}
	key := name
	if prefix != "" {
		key = prefix + "/" + dirName(dir)
	}
	return &manifestInfo{
		name:        name,
		version:     asString(m["version"]),
		description: asString(m["description"]),
		key:         key,
	}
}

func dirName(dir string) string { return filepath.Base(dir) }

func nativeManifestFile(dir string) string {
	for _, n := range []string{"plugin.yaml", "plugin.yml"} {
		p := filepath.Join(dir, n)
		if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

func hasPortableManifest(dir string) bool {
	p := filepath.Join(dir, "plugin.json")
	st, err := os.Lstat(p)
	if err != nil {
		return false
	}
	return st.Mode().IsRegular() || st.Mode()&os.ModeSymlink != 0
}

func loadYAMLManifest(path string) map[string]any {
	b, err := os.ReadFile(path)
	if err != nil {
		return map[string]any{}
	}
	var v any
	if err := yaml.Unmarshal(b, &v); err != nil {
		return map[string]any{}
	}
	return asStringKeyedMap(v)
}

func loadJSONManifest(path string) (map[string]any, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, false
	}
	m := asStringKeyedMap(v)
	if m == nil {
		return nil, false
	}
	return m, true
}

func asStringKeyedMap(v any) map[string]any {
	switch x := v.(type) {
	case map[string]any:
		return x
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			ks, ok := k.(string)
			if !ok {
				continue
			}
			out[ks] = val
		}
		return out
	default:
		return map[string]any{}
	}
}

func asString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	default:
		return ""
	}
}

// KindOf reads kind from a native manifest (empty when missing/unreadable).
func KindOf(dir string) string {
	p := nativeManifestFile(dir)
	if p == "" {
		return ""
	}
	m := loadYAMLManifest(p)
	k := strings.TrimSpace(asString(m["kind"]))
	if k == "" {
		return "standalone"
	}
	return strings.ToLower(k)
}
