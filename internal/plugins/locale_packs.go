package plugins

import (
	"os"
	"path/filepath"
	"strings"
)

// LocalePack is a declarative plugin language pack. Reading it never imports
// the plugin module or invokes a plugin hook.
type LocalePack struct {
	Name, Dir string
	Names     map[string]string
	RTL       map[string]bool
}

func LocalePacks(home string) []LocalePack {
	sel, err := ReadSelection(home)
	if err != nil {
		return nil
	}
	root := UserPluginsDir(home)
	var packs []LocalePack
	for _, e := range DiscoverAll(home) {
		if e.Source == "entrypoint" || Status(e, sel.Enabled, sel.Disabled, nil, root) != "enabled" {
			continue
		}
		if st, err := os.Lstat(e.Dir); err != nil || !st.IsDir() {
			continue
		}
		if (e.Key == "memory" || strings.HasPrefix(e.Key, "memory/")) && ActiveMemoryProvider(home) != e.Name {
			continue
		}
		path := filepath.Join(e.Dir, "locales")
		if st, err := os.Lstat(path); err != nil || !st.IsDir() {
			continue
		}
		manifest := nativeManifestFile(e.Dir)
		if manifest == "" {
			continue
		}
		raw := loadYAMLManifest(manifest)["provides_locales"]
		if len(parseProvidesLocales(raw)) == 0 {
			continue
		}
		pack := LocalePack{Name: e.Name, Dir: path, Names: map[string]string{}, RTL: map[string]bool{}}
		items, ok := raw.([]any)
		if !ok {
			items = []any{raw}
		}
		for _, v := range items {
			m, _ := v.(map[string]any)
			id := normalizeLanguageID(asString(m["id"]))
			if !isLanguageID(id) {
				continue
			}
			if name, _ := m["endonym"].(string); name != "" {
				pack.Names[id] = name
			}
			pack.RTL[id], _ = m["rtl"].(bool)
		}
		packs = append(packs, pack)
	}
	return packs
}
