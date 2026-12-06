package plugins

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// ExportPack is official export_pack: pack YAML text + warning strings (plain).
func ExportPack(home string, enabledOnly bool, packName string) (text string, warnings []string, err error) {
	if packName == "" {
		packName = "my-hermes-pack"
	}
	meta := ReadInstallMetadata(home)
	sel, _ := ReadSelection(home)
	enabled := sel.Enabled

	root := UserPluginsDir(home)
	ents, _ := os.ReadDir(root)
	var installed []string
	for _, e := range ents {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		installed = append(installed, e.Name())
	}
	sort.Strings(installed)
	if enabledOnly {
		var filtered []string
		for _, n := range installed {
			if _, ok := enabled[n]; ok {
				filtered = append(filtered, n)
			}
		}
		installed = filtered
	}

	pluginRows := make([]any, 0)
	configSeeds := pyval.NewMap()
	for _, pluginID := range installed {
		rec := meta[pluginID]
		source := asString(rec["source"])
		revision := asString(rec["revision"])
		entry, warn := PackProvenanceExportEntry(pluginID, source, revision)
		if warn != "" {
			warnings = append(warnings, warn)
			continue
		}
		// Preserve official key order: repo, ref, optional subdir.
		row := pyval.NewMap()
		if repo, _ := entry["repo"].(string); repo != "" {
			row.Set("repo", repo)
		}
		if ref, _ := entry["ref"].(string); ref != "" {
			row.Set("ref", ref)
		}
		if sub, _ := entry["subdir"].(string); sub != "" {
			row.Set("subdir", sub)
		}
		pluginRows = append(pluginRows, row)
		if seed := sanitizedEntryConfig(home, pluginID); seed != nil {
			configSeeds.Set(pluginID, seed)
		}
	}

	doc := pyval.NewMap()
	doc.Set("name", packName)
	doc.Set("description", "Exported by `hermes plugins pack export`.")
	doc.Set("version", "1.0.0")
	doc.Set("plugins", pluginRows)
	if len(configSeeds.Keys) > 0 {
		doc.Set("config", configSeeds)
	}

	text = pyval.YAMLDump(doc)
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if len(warnings) > 0 {
		text = FormatPackExportWarnings(warnings) + text
	}
	return text, warnings, nil
}

func sanitizedEntryConfig(home, pluginID string) *pyval.Map {
	user, err := config.LoadUser(filepath.Join(home, "config.yaml"))
	if err != nil || user == nil {
		return nil
	}
	pluginsM, _ := user.M["plugins"].(*pyval.Map)
	if pluginsM == nil {
		return nil
	}
	entriesM, _ := pluginsM.M["entries"].(*pyval.Map)
	if entriesM == nil {
		return nil
	}
	entryM, _ := entriesM.M[pluginID].(*pyval.Map)
	if entryM == nil {
		return nil
	}
	raw := map[string]any{}
	for _, k := range entryM.Keys {
		raw[k] = pyvalToPlain(entryM.M[k])
	}
	stripped, _ := StripForbiddenKeys(raw).(map[string]any)
	if len(stripped) == 0 {
		return nil
	}
	// Preserve entry key order from the original map where possible.
	out := pyval.NewMap()
	for _, k := range entryM.Keys {
		if v, ok := stripped[k]; ok {
			out.Set(k, v)
		}
	}
	for k, v := range stripped {
		if _, ok := out.M[k]; !ok {
			out.Set(k, v)
		}
	}
	return out
}

func pyvalToPlain(v any) any {
	switch t := v.(type) {
	case *pyval.Map:
		out := map[string]any{}
		for _, k := range t.Keys {
			out[k] = pyvalToPlain(t.M[k])
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, it := range t {
			out[i] = pyvalToPlain(it)
		}
		return out
	default:
		return v
	}
}
