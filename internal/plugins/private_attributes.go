package plugins

import (
	_ "embed"
	"fmt"
	"sort"
	"strings"
	"sync"

	pyast "github.com/go-python/gpython/ast"
	"github.com/go-python/gpython/parser"
	"github.com/go-python/gpython/py"
)

//go:embed data/core_private_methods.txt
var corePrivateMethodsTxt []byte

var (
	corePrivateOnce sync.Once
	corePrivateSet  map[string]bool
)

func loadCorePrivateMethods() map[string]bool {
	corePrivateOnce.Do(func() {
		corePrivateSet = map[string]bool{}
		for _, line := range strings.Split(string(corePrivateMethodsTxt), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			corePrivateSet[line] = true
		}
	})
	return corePrivateSet
}

func ownPluginNames(files []pyFile) map[string]bool {
	own := map[string]bool{}
	for _, f := range files {
		mod, err := parser.Parse(strings.NewReader(f.src), f.rel, py.ExecMode)
		if err != nil {
			continue
		}
		func() {
			defer func() { recover() }()
			pyast.Walk(mod, func(n pyast.Ast) bool {
				switch t := n.(type) {
				case *pyast.FunctionDef:
					own[string(t.Name)] = true
				case *pyast.ClassDef:
					own[string(t.Name)] = true
				case *pyast.Attribute:
					if t.Ctx == pyast.Store || t.Ctx == pyast.AugStore {
						own[string(t.Attr)] = true
					}
				case *pyast.Name:
					if t.Ctx == pyast.Store || t.Ctx == pyast.AugStore || t.Ctx == pyast.Del {
						own[string(t.Id)] = true
					}
				}
				return true
			})
		}()
	}
	return own
}

func truncateExpr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// PrivateAttributeFindings is official private_attribute_findings (warn-only AST;
// embedded v0.23.6 core private method set — no live Hermes checkout walk).
func PrivateAttributeFindings(pluginDir string) []string {
	files := parsePluginPython(pluginDir)
	if len(files) == 0 {
		return nil
	}
	private := loadCorePrivateMethods()
	own := ownPluginNames(files)
	type hit struct {
		rel, expr string
		line      int
	}
	var found []hit
	seen := map[string]bool{}
	for _, f := range files {
		mod, err := parser.Parse(strings.NewReader(f.src), f.rel, py.ExecMode)
		if err != nil {
			continue
		}
		func() {
			defer func() { recover() }()
			pyast.Walk(mod, func(n pyast.Ast) bool {
				attr, ok := n.(*pyast.Attribute)
				if !ok {
					return true
				}
				name := string(attr.Attr)
				if !private[name] || own[name] {
					return true
				}
				if recv, ok := attr.Value.(*pyast.Name); ok {
					id := string(recv.Id)
					if id == "self" || id == "cls" {
						return true
					}
				}
				line := 0
				if ln := attr.GetLineno(); ln > 0 {
					line = ln
				}
				expr := truncateExpr(renderExpr(attr), 80)
				key := fmt.Sprintf("%s|%d|%s", f.rel, line, expr)
				if seen[key] {
					return true
				}
				seen[key] = true
				found = append(found, hit{rel: f.rel, line: line, expr: expr})
				return true
			})
		}()
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].rel != found[j].rel {
			return found[i].rel < found[j].rel
		}
		if found[i].line != found[j].line {
			return found[i].line < found[j].line
		}
		return found[i].expr < found[j].expr
	})
	out := make([]string, 0, len(found))
	for _, h := range found {
		out = append(out, fmt.Sprintf("%s:%d %s", h.rel, h.line, h.expr))
	}
	return out
}

func warnPrivateSites(report *ValidationReport, label string, hits []string) {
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
	report.warn(label + " (catalog rule 9: public surfaces only; these can break on any release): " +
		strings.Join(shown, "; ") + more +
		". Use ctx.* / documented plugin APIs, or open an issue for the seam you need.")
}
