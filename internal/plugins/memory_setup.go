package plugins

import (
	"os"
	"path/filepath"
	"strings"

	pyast "github.com/go-python/gpython/ast"
	"github.com/go-python/gpython/parser"
	"github.com/go-python/gpython/py"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// MemoryCandidate is the part of the memory plugin contract that can be
// inspected without importing a package or running its setup commands.
type MemoryCandidate struct {
	Name                               string
	Fields                             []map[string]any
	Ready                              *bool
	Disabled, PostSetup, DynamicSchema bool
	DisableReason                      string
	Manifest                           map[string]any
}

func (p MemoryCandidate) SetupHint() string {
	var api, local bool
	for _, field := range p.Fields {
		if field["secret"] == true {
			api = true
		} else {
			local = true
		}
	}
	switch {
	case api && local:
		return "API key / local"
	case api:
		return "requires API key"
	case local:
		return "local"
	}
	return "no setup needed"
}

// MemoryCandidates follows the bundled, user, then opt-in project order.
// Symlinks are not followed for plugin manifests, roots, or module files.
func MemoryCandidates(home string) []MemoryCandidate {
	user := UserPluginsDir(home)
	roots := []string{strings.TrimSpace(os.Getenv("HERMES_BUNDLED_MEMORY_PLUGINS")), filepath.Join(user, "memory"), user}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("HERMES_ENABLE_PROJECT_PLUGINS"))) {
	case "1", "true", "yes", "on":
		roots = append(roots, filepath.Join(".hermes", "plugins"))
	}
	sel, err := ReadSelection(home)
	if err != nil {
		return nil
	}
	var out []MemoryCandidate
	seen := map[string]bool{}
	for i, root := range roots {
		if root == "" {
			continue
		}
		if st, e := os.Lstat(root); e != nil || !st.IsDir() {
			continue
		}
		if i == 1 || i == 3 {
			if st, e := os.Lstat(filepath.Dir(root)); e != nil || !st.IsDir() {
				continue
			}
		}
		entries, _ := os.ReadDir(root)
		for _, d := range entries {
			name := d.Name()
			if !d.IsDir() || seen[name] || !IsValidNamespace(name) || strings.HasPrefix(name, "_") {
				continue
			}
			dir := filepath.Join(root, name)
			if st, e := os.Lstat(filepath.Join(dir, "__init__.py")); e != nil || !st.Mode().IsRegular() {
				continue
			}
			p := MemoryCandidate{Name: name}
			mods, _ := os.ReadDir(dir)
			for _, mod := range mods {
				if !strings.HasSuffix(mod.Name(), ".py") || !mod.Type().IsRegular() {
					continue
				}
				path := filepath.Join(dir, mod.Name())
				if st, e := os.Lstat(path); e != nil || !st.Mode().IsRegular() || st.Size() > 2<<20 {
					continue
				}
				data, e := os.ReadFile(path)
				if e == nil && p.inspectModule(mod.Name(), strings.TrimPrefix(string(data), "\ufeff")) {
					seen[name] = true
				}
			}
			if !seen[name] {
				continue
			}
			if m := nativeManifestFile(dir); m != "" {
				p.Manifest = loadYAMLManifest(m)
			}
			if i > 0 {
				for _, key := range []string{name, "memory/" + name, asString(p.Manifest["name"])} {
					if _, ok := sel.Disabled[key]; ok && key != "" {
						p.Disabled = true
					}
					if r, ok := sel.Record[key].(*pyval.Map); ok {
						p.DisableReason, _ = r.M["reason"].(string)
					}
				}
			}
			out = append(out, p)
		}
	}
	return out
}

func (p *MemoryCandidate) inspectModule(file, source string) (found bool) {
	defer func() {
		if recover() != nil {
			found = false
		}
	}()
	mod, e := parser.Parse(strings.NewReader(source), file, py.ExecMode)
	if e != nil {
		// Unsupported syntax must never silently skip a provider-owned setup hook.
		if strings.Contains(source, "MemoryProvider") || strings.Contains(source, "register_memory_provider(") {
			p.PostSetup = p.PostSetup || strings.Contains(source, "def post_setup(")
			p.DynamicSchema = p.DynamicSchema || strings.Contains(source, "def get_config_schema(")
			return true
		}
		return false
	}
	aliases := map[string]bool{"MemoryProvider": true}
	pyast.Walk(mod, func(n pyast.Ast) bool {
		switch x := n.(type) {
		case *pyast.ImportFrom:
			for _, alias := range x.Names {
				if alias.Name == "MemoryProvider" && alias.AsName != "" {
					aliases[string(alias.AsName)] = true
				}
			}
		case *pyast.Call:
			if memorySymbol(x.Func) == "register_memory_provider" {
				found = true
			}
		case *pyast.ClassDef:
			for _, base := range x.Bases {
				if aliases[memorySymbol(base)] {
					found = true
				}
			}
		case *pyast.FunctionDef:
			switch x.Name {
			case "post_setup":
				p.PostSetup = true
			case "is_available":
				if val, ok := memoryReturn(x); ok {
					if ready, ok := val.(bool); ok {
						p.Ready = &ready
					}
				}
			case "get_config_schema":
				v, ok := memoryReturn(x)
				fields, list := v.([]any)
				if !ok || !list {
					p.DynamicSchema = true
					break
				}
				for _, raw := range fields {
					field, ok := raw.(map[string]any)
					key, _ := field["key"].(string)
					if !ok || key == "" {
						p.DynamicSchema = true
						break
					}
					p.Fields = append(p.Fields, field)
				}
			}
		}
		return true
	})
	return found
}

func memorySymbol(e pyast.Expr) string {
	switch v := e.(type) {
	case *pyast.Name:
		return string(v.Id)
	case *pyast.Attribute:
		return string(v.Attr)
	}
	return ""
}

func memoryReturn(fn *pyast.FunctionDef) (any, bool) {
	body := fn.Body
	if len(body) == 2 {
		if doc, ok := body[0].(*pyast.ExprStmt); ok {
			if _, ok := doc.Value.(*pyast.Str); ok {
				body = body[1:]
			}
		}
	}
	if len(body) != 1 {
		return nil, false
	}
	ret, ok := body[0].(*pyast.Return)
	if !ok {
		return nil, false
	}
	return memoryLiteral(ret.Value, 0)
}

// Accept literal data only. Never evaluate arbitrary calls, interpolations,
// comprehensions, attribute lookups or runtime defaults.
func memoryLiteral(e pyast.Expr, depth int) (any, bool) {
	if depth > 20 {
		return nil, false
	}
	switch x := e.(type) {
	case *pyast.Str:
		return string(x.S), true
	case *pyast.NameConstant:
		if b, ok := x.Value.(py.Bool); ok {
			return bool(b), true
		}
		if x.Value == py.None {
			return nil, true
		}
	case *pyast.Num:
		switch n := x.N.(type) {
		case py.Int:
			return int64(n), true
		case py.Float:
			return float64(n), true
		}
	case *pyast.Dict:
		dict := map[string]any{}
		for i, k := range x.Keys {
			key, ok := k.(*pyast.Str)
			if !ok {
				return nil, false
			}
			val, ok := memoryLiteral(x.Values[i], depth+1)
			if !ok {
				return nil, false
			}
			dict[string(key.S)] = val
		}
		return dict, true
	case *pyast.List:
		list := make([]any, len(x.Elts))
		for i, raw := range x.Elts {
			v, ok := memoryLiteral(raw, depth+1)
			if !ok {
				return nil, false
			}
			list[i] = v
		}
		return list, true
	}
	return nil, false
}
