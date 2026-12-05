package plugins

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	pyast "github.com/go-python/gpython/ast"
	"github.com/go-python/gpython/parser"
	"github.com/go-python/gpython/py"
)

//go:embed data/plugin_api.json
var pluginAPIJSON []byte

const privateImportShown = 10

var (
	publicAPIOnce sync.Once
	publicAPISet  map[string]bool
)

func loadPublicAPI() map[string]bool {
	publicAPIOnce.Do(func() {
		publicAPISet = map[string]bool{}
		var doc struct {
			Groups []struct {
				Entries []string `json:"entries"`
			} `json:"groups"`
		}
		if err := json.Unmarshal(pluginAPIJSON, &doc); err != nil {
			return
		}
		for _, g := range doc.Groups {
			for _, e := range g.Entries {
				publicAPISet[e] = true
			}
		}
	})
	return publicAPISet
}

func currentModuleName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return name
	}
	// Apply MOVES like official current_name: longest matching prefix.
	bestOld, bestNew := "", ""
	for old, neu := range hermesMoves {
		if name == old || strings.HasPrefix(name, old+".") {
			if len(old) > len(bestOld) {
				bestOld, bestNew = old, neu
			}
		}
	}
	if bestOld == "" {
		return name
	}
	if name == bestOld {
		return bestNew
	}
	return bestNew + name[len(bestOld):]
}

func originalModuleName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return name
	}
	inverse := map[string]string{}
	// Prefer non-hermes_agent originals (official PathMoves.inverse).
	type kv struct{ old, neu string }
	var items []kv
	for old, neu := range hermesMoves {
		items = append(items, kv{old, neu})
	}
	sort.Slice(items, func(i, j int) bool {
		ai := strings.HasPrefix(items[i].old, "hermes_agent.")
		aj := strings.HasPrefix(items[j].old, "hermes_agent.")
		if ai != aj {
			return !ai && aj
		}
		return items[i].old < items[j].old
	})
	for _, it := range items {
		if _, ok := inverse[it.neu]; !ok {
			inverse[it.neu] = it.old
		}
	}
	cur := name
	for step := 0; step < 8; step++ {
		bestNew, bestOld := "", ""
		for neu, old := range inverse {
			if cur == neu || strings.HasPrefix(cur, neu+".") {
				if len(neu) > len(bestNew) {
					bestNew, bestOld = neu, old
				}
			}
		}
		if bestNew == "" {
			break
		}
		next := bestOld
		if cur != bestNew {
			next = bestOld + cur[len(bestNew):]
		}
		if next == cur {
			break
		}
		cur = next
	}
	return cur
}

func isPublicImport(module, name string) bool {
	api := loadPublicAPI()
	target := module
	if name != "" {
		target = module + "." + name
	}
	cands := map[string]bool{
		originalModuleName(target): true,
		currentModuleName(target):  true,
	}
	for c := range cands {
		if api[c] {
			return true
		}
	}
	mods := map[string]bool{
		originalModuleName(module): true,
		currentModuleName(module):  true,
	}
	for mod := range mods {
		if name != "" && api[mod+":"+name] {
			return true
		}
		if api[mod] && !strings.HasPrefix(name, "_") {
			return true
		}
	}
	return false
}

func localModules(rels []string) map[string]bool {
	out := map[string]bool{}
	for _, rel := range rels {
		rel = strings.TrimSuffix(filepath.ToSlash(rel), ".py")
		parts := strings.Split(rel, "/")
		if len(parts) > 0 && parts[len(parts)-1] == "__init__" {
			parts = parts[:len(parts)-1]
		}
		for start := 0; start < len(parts); start++ {
			for end := start + 1; end <= len(parts); end++ {
				out[strings.Join(parts[start:end], ".")] = true
			}
		}
	}
	return out
}

func isOwnModulePath(module string, local map[string]bool) bool {
	return local[module]
}

func isHermesImport(module, name string, local map[string]bool) bool {
	head := strings.Split(module, ".")[0]
	if !hermesPackages[head] {
		return false
	}
	if local[module] {
		return false
	}
	own := isOwnModulePath(module, local)
	if name != "" && isOwnModulePath(module+"."+name, local) {
		own = true
	}
	return !own
}

func privateTarget(module, name string, local map[string]bool) string {
	target := module
	if name != "" {
		target = module + "." + name
	}
	if isHermesImport(module, name, local) && !isPublicImport(module, name) {
		return target
	}
	return ""
}

type importHit struct {
	rel, target, module string
	line                int
}

// PrivateImportFindings is official private_import_findings (AST-only; never imports).
func PrivateImportFindings(pluginDir string) []string {
	files := parsePluginPython(pluginDir)
	var rels []string
	for _, f := range files {
		rels = append(rels, f.rel)
	}
	local := localModules(rels)
	var found []importHit
	seenKey := map[string]bool{}
	for _, f := range files {
		hits := collectImportHits(f.rel, f.src, local)
		for _, h := range hits {
			key := fmt.Sprintf("%s:%d:%s", h.rel, h.line, h.target)
			if seenKey[key] {
				continue
			}
			seenKey[key] = true
			found = append(found, h)
		}
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].rel != found[j].rel {
			return found[i].rel < found[j].rel
		}
		if found[i].line != found[j].line {
			return found[i].line < found[j].line
		}
		return found[i].target < found[j].target
	})
	// First site of each distinct module, then the rest (official).
	seenMod := map[string]bool{}
	var first, rest []importHit
	for _, h := range found {
		if !seenMod[h.module] {
			seenMod[h.module] = true
			first = append(first, h)
		} else {
			rest = append(rest, h)
		}
	}
	var out []string
	for _, h := range append(first, rest...) {
		out = append(out, fmt.Sprintf("%s:%d %s", h.rel, h.line, h.target))
	}
	return out
}

type pyFile struct {
	rel, src string
}

func parsePluginPython(pluginDir string) []pyFile {
	var out []pyFile
	for _, rel := range listPluginPy(pluginDir) {
		parts := strings.Split(filepath.ToSlash(rel), "/")
		skip := false
		for _, p := range parts[:len(parts)-1] {
			if strings.HasPrefix(p, ".") {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		abs := filepath.Join(pluginDir, rel)
		if !underDir(pluginDir, abs) {
			continue
		}
		st, err := os.Lstat(abs)
		if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			continue
		}
		src := strings.TrimPrefix(string(data), "\ufeff")
		out = append(out, pyFile{rel: filepath.ToSlash(rel), src: src})
	}
	return out
}

func collectImportHits(rel, src string, local map[string]bool) []importHit {
	mod, err := parser.Parse(strings.NewReader(src), rel, py.ExecMode)
	if err != nil {
		return nil
	}
	var hits []importHit
	typeChecking := map[pyast.Ast]bool{}
	defer func() { recover() }()
	// Mark TYPE_CHECKING blocks.
	pyast.Walk(mod, func(n pyast.Ast) bool {
		iff, ok := n.(*pyast.If)
		if !ok {
			return true
		}
		name := ""
		switch t := iff.Test.(type) {
		case *pyast.Name:
			name = string(t.Id)
		case *pyast.Attribute:
			name = string(t.Attr)
		}
		if name != "TYPE_CHECKING" {
			return true
		}
		for _, stmt := range iff.Body {
			pyast.Walk(stmt, func(x pyast.Ast) bool {
				typeChecking[x] = true
				return true
			})
		}
		return true
	})
	pyast.Walk(mod, func(n pyast.Ast) bool {
		if typeChecking[n] {
			return true
		}
		line := 0
		if s, ok := n.(pyast.Stmt); ok {
			if ln := s.GetLineno(); ln > 0 {
				line = ln
			}
		}
		switch t := n.(type) {
		case *pyast.Import:
			for _, a := range t.Names {
				module := string(a.Name)
				if target := privateTarget(module, "", local); target != "" {
					hits = append(hits, importHit{rel: rel, line: line, target: target, module: module})
				}
			}
		case *pyast.ImportFrom:
			if t.Level != 0 {
				return true
			}
			module := string(t.Module)
			if module == "" {
				return true
			}
			for _, a := range t.Names {
				name := string(a.Name)
				if target := privateTarget(module, name, local); target != "" {
					hits = append(hits, importHit{rel: rel, line: line, target: target, module: module})
				}
			}
		}
		return true
	})
	return hits
}

// checkPrivateImports warns (never fails) — official check_private_imports import half.
// Private attribute access leftover (needs core handle method harvest).
func checkPrivateImports(report *ValidationReport, pluginDir string) {
	hits := PrivateImportFindings(pluginDir)
	if len(hits) == 0 {
		return
	}
	more := ""
	if len(hits) > privateImportShown {
		more = fmt.Sprintf("; and %d more", len(hits)-privateImportShown)
	}
	shown := hits
	if len(shown) > privateImportShown {
		shown = shown[:privateImportShown]
	}
	report.warn("private core imports (catalog rule 9: public surfaces only; these can break on any release): " +
		strings.Join(shown, "; ") + more +
		". Use ctx.* / documented plugin APIs, or open an issue for the seam you need.")
}
