// Package skins ports the parts of official hermes_cli/skin_engine.py (v0.23.6) the CLI needs:
// the built-in skin table, user skin discovery under <HERMES_HOME>/skins, and load_skin.
package skins

import (
	_ "embed"
	"os"
	"path/filepath"
	"sort"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// builtin_skins.json: for every official _BUILTIN_SKINS entry, its description and the resolved
// SkinConfig colors / branding / tool_prefix (merged over "default"), dumped from v0.23.6.
//
//go:embed builtin_skins.json
var builtinJSON []byte

type Skin struct {
	Name, Description, Source string
}

func builtins() []*pyval.Map {
	v, _ := pyval.FromJSON(builtinJSON)
	var out []*pyval.Map
	for _, e := range v.([]any) {
		out = append(out, e.(*pyval.Map))
	}
	return out
}

func Dir() string { return filepath.Join(home.Dir(), "skins") }

// LoadYAML is _load_skin_from_yaml: the mapping, or nil when unreadable or missing "name".
func LoadYAML(path string) *pyval.Map {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		b = b[3:]
	}
	v, err := pyval.FromYAML(b)
	if err != nil {
		return nil
	}
	m, ok := v.(*pyval.Map)
	if !ok || m == nil {
		return nil
	}
	if _, has := m.M["name"]; !has {
		return nil
	}
	return m
}

// List is list_skins: built-ins first, then user skins (sorted by file name) that do not
// shadow a name already listed.
func List() []Skin {
	var out []Skin
	seen := map[string]bool{}
	for _, b := range builtins() {
		n := b.M["name"].(string)
		out = append(out, Skin{n, pyval.Str(b.M["description"]), "builtin"})
		seen[n] = true
	}
	files, _ := filepath.Glob(filepath.Join(Dir(), "*.yaml"))
	sort.Strings(files)
	for _, f := range files {
		data := LoadYAML(f)
		if data == nil {
			continue
		}
		name := pyval.Str(data.M["name"])
		if seen[name] {
			continue
		}
		desc := ""
		if d, ok := data.M["description"]; ok {
			desc = pyval.Str(d)
		}
		out = append(out, Skin{name, desc, "user"})
		seen[name] = true
	}
	return out
}

// Resolved is the SkinConfig fields `hermes skin set` copies when forking a built-in.
type Resolved struct {
	Colors, Branding *pyval.Map
	ToolPrefix       any
	Found            bool
}

// LoadBuiltinOrDefault is load_skin for a name with no user file: the built-in, else default.
func LoadBuiltinOrDefault(name string) Resolved {
	bs := builtins()
	pick := bs[0]
	found := false
	for _, b := range bs {
		if b.M["name"] == name {
			pick, found = b, true
		}
	}
	return Resolved{Colors: pick.M["colors"].(*pyval.Map), Branding: pick.M["branding"].(*pyval.Map), ToolPrefix: pick.M["tool_prefix"], Found: found}
}
