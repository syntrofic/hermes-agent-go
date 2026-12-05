package store

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// toolEmojisForHome is official load_skin(display.skin).tool_emojis for the
// serving profile home used by _project_for_display → tool_labels_for_call.
//
// Official path: init_skin_from_config reads display.skin (default "default"),
// then load_skin prefers $<home>/skins/<name>.yaml before a built-in. Built-in
// default defines no tool_emojis, so section() is {}. This helper only opens the
// single configured name under home/skins (no directory scan, no theme switch
// RPC, never a real user ~/.hermes). Missing/unreadable/invalid files fail soft
// to an empty map. Symlinks that escape home are refused.
func toolEmojisForHome(home string) map[string]string {
	if home == "" {
		return map[string]string{}
	}
	home = filepath.Clean(home)
	name := skinNameFromHome(home)
	path := filepath.Join(home, "skins", name+".yaml")
	if filepath.Base(path) != name+".yaml" {
		return map[string]string{}
	}
	if !pathWithinHome(home, path) {
		return map[string]string{}
	}
	resolved, ok := resolveRegularFileUnderHome(home, path)
	if !ok {
		// No user skin file: official built-ins (including default) have no
		// tool_emojis section → empty override map.
		return map[string]string{}
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return map[string]string{}
	}
	v, err := pyval.FromYAML(data)
	if err != nil {
		return map[string]string{}
	}
	root, ok := v.(*pyval.Map)
	if !ok || root == nil {
		return map[string]string{}
	}
	return stringStringSection(root, "tool_emojis")
}

func skinNameFromHome(home string) string {
	cfg, err := config.LoadUser(filepath.Join(home, "config.yaml"))
	if err != nil || cfg == nil {
		return "default"
	}
	disp, _ := cfg.Get("display")
	m, ok := disp.(*pyval.Map)
	if !ok || m == nil {
		return "default"
	}
	raw, _ := m.Get("skin")
	s, _ := raw.(string)
	s = strings.TrimSpace(s)
	if s == "" || strings.ContainsAny(s, `/\`) || strings.Contains(s, "..") {
		return "default"
	}
	return s
}

// stringStringSection mirrors official _build_skin_config.section for tool_emojis:
// only a mapping of string values is kept; any other type is ignored as {}.
func stringStringSection(root *pyval.Map, key string) map[string]string {
	raw, ok := root.Get(key)
	if !ok || raw == nil {
		return map[string]string{}
	}
	m, ok := raw.(*pyval.Map)
	if !ok || m == nil {
		return map[string]string{}
	}
	out := make(map[string]string, len(m.Keys))
	for _, k := range m.Keys {
		v, _ := m.Get(k)
		s, ok := v.(string)
		if !ok {
			continue
		}
		out[k] = s
	}
	return out
}

func pathWithinHome(home, path string) bool {
	home = filepath.Clean(home)
	path = filepath.Clean(path)
	rel, err := filepath.Rel(home, path)
	if err != nil {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false
	}
	return true
}

func resolveRegularFileUnderHome(home, path string) (string, bool) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", false
	}
	resolved := path
	if info.Mode()&os.ModeSymlink != 0 {
		link, err := filepath.EvalSymlinks(path)
		if err != nil || !pathWithinHome(home, link) {
			return "", false
		}
		resolved = link
		info, err = os.Stat(resolved)
		if err != nil {
			return "", false
		}
	}
	if !info.Mode().IsRegular() || !pathWithinHome(home, resolved) {
		return "", false
	}
	return resolved, true
}
