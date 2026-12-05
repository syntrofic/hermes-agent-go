package plugins

import (
	"strconv"
	"strings"

	pyast "github.com/go-python/gpython/ast"
	"github.com/go-python/gpython/parser"
	"github.com/go-python/gpython/py"
)

// Top-level Hermes packages (official plugin_isolation_audit.HERMES_PACKAGES).
var hermesPackages = map[string]bool{
	"agent": true, "tools": true, "browser": true, "speech": true, "approval": true,
	"bots": true, "terminal_backends": true, "hermes_cli": true, "gateway": true,
	"cron": true, "providers": true, "plugins": true, "tui_gateway": true,
	"acp_adapter": true, "run_agent": true, "cli": true, "model_tools": true,
	"toolsets": true, "hermes_state": true, "hermes_constants": true,
	"hermes_logging": true, "hermes_time": true, "utils": true,
	"registration_lifecycle": true, "hermes_platform": true, "hermes_agent": true,
}

// Direct registry mutations (official _DIRECT_REGISTRY_CALLS; current_module duals
// for tools.registry / gateway.platform_registry / providers are identity in v0.23.6).
var directRegistryCalls = map[string]map[string]bool{
	"tools.registry":            {"register": true, "deregister": true},
	"gateway.platform_registry": {"register": true},
	"providers":                 {"register_provider": true},
}

var providersModules = map[string]bool{
	"providers": true,
}

// auditPythonAST runs the official _SourceVisitor subset over one file.
// Returns reasons and ok=false when the source is not parseable by gpython
// (e.g. f-strings / async); caller should fall back to the P11h strip-scan.
func auditPythonAST(rel, src string, modelProvider bool) (reasons []string, ok bool) {
	src = strings.TrimPrefix(src, "\ufeff")
	mod, err := parser.Parse(strings.NewReader(src), rel, py.ExecMode)
	if err != nil {
		return nil, false
	}
	v := &sourceVisitor{
		rel:           rel,
		modelProvider: modelProvider,
		aliases:       map[string]string{},
	}
	// Recover from gpython Walk panics on unexpected node kinds.
	defer func() {
		if r := recover(); r != nil {
			reasons = nil
			ok = false
		}
	}()
	pyast.Walk(mod, v.visit)
	return v.reasons, true
}

type sourceVisitor struct {
	rel           string
	modelProvider bool
	aliases       map[string]string
	reasons       []string
	curLine       int
}

func (v *sourceVisitor) visit(n pyast.Ast) bool {
	if s, ok := n.(pyast.Stmt); ok {
		if ln := s.GetLineno(); ln > 0 {
			v.curLine = ln
		}
	}
	switch t := n.(type) {
	case *pyast.Import:
		v.visitImport(t)
	case *pyast.ImportFrom:
		v.visitImportFrom(t)
	case *pyast.Assign:
		for _, target := range t.Targets {
			v.flagWrite(target, v.lineOf(t))
		}
	case *pyast.AugAssign:
		v.flagWrite(t.Target, v.lineOf(t))
	case *pyast.Call:
		v.visitCall(t)
	case *pyast.ClassDef:
		v.visitClassDef(t)
	}
	return true
}

func (v *sourceVisitor) lineOf(n interface{ GetLineno() int }) int {
	if n != nil {
		if ln := n.GetLineno(); ln > 0 {
			return ln
		}
	}
	if v.curLine > 0 {
		return v.curLine
	}
	return 1
}

func hermesModule(module string) bool {
	head, _, _ := strings.Cut(module, ".")
	return hermesPackages[head]
}

func (v *sourceVisitor) visitImport(node *pyast.Import) {
	for _, alias := range node.Names {
		name := string(alias.Name)
		if !hermesModule(name) {
			continue
		}
		asName := string(alias.AsName)
		if asName != "" {
			v.aliases[asName] = name
			continue
		}
		head, _, _ := strings.Cut(name, ".")
		v.aliases[head] = head
	}
}

func (v *sourceVisitor) visitImportFrom(node *pyast.ImportFrom) {
	if node.Level != 0 {
		return
	}
	mod := string(node.Module)
	if mod == "" || !hermesModule(mod) {
		return
	}
	for _, alias := range node.Names {
		name := string(alias.Name)
		if name == "*" {
			continue
		}
		local := string(alias.AsName)
		if local == "" {
			local = name
		}
		v.aliases[local] = mod + "." + name
	}
}

func (v *sourceVisitor) resolve(expr pyast.Expr) string {
	switch t := expr.(type) {
	case *pyast.Name:
		return v.aliases[string(t.Id)]
	case *pyast.Attribute:
		base := v.resolve(t.Value)
		if base == "" {
			return ""
		}
		return base + "." + string(t.Attr)
	default:
		return ""
	}
}

func (v *sourceVisitor) flagWrite(target pyast.Expr, line int) {
	attr, ok := target.(*pyast.Attribute)
	if !ok {
		return
	}
	owner := v.resolve(attr.Value)
	if owner == "" {
		return
	}
	v.reasons = append(v.reasons,
		v.rel+":"+itoa(line)+" patches "+owner+"."+string(attr.Attr)+
			" (a Hermes module attribute; the host's copy is not the one Hermes runs)")
}

func (v *sourceVisitor) visitCall(node *pyast.Call) {
	line := v.lineOf(node)
	switch funcNode := node.Func.(type) {
	case *pyast.Name:
		if string(funcNode.Id) == "setattr" && len(node.Args) > 0 {
			owner := v.resolve(node.Args[0])
			if owner != "" {
				v.reasons = append(v.reasons,
					v.rel+":"+itoa(line)+" setattr() on "+owner+" (patches a Hermes module)")
			}
		}
		v.flagRegistryCall(v.aliases[string(funcNode.Id)], line)
	case *pyast.Attribute:
		name := string(funcNode.Attr)
		if why, bad := hostUnsupportedCtx[name]; bad {
			v.reasons = append(v.reasons,
				v.rel+":"+itoa(line)+" ctx."+name+"(): "+why)
		}
		v.flagRegistryCall(v.resolve(funcNode), line)
	}
}

func (v *sourceVisitor) flagRegistryCall(target string, line int) {
	if target == "" {
		return
	}
	module, attr, ok := cutLastDot(target)
	if !ok {
		return
	}
	if v.modelProvider && attr == "register_provider" && providersModules[module] {
		return
	}
	if attrs, ok := directRegistryCalls[module]; ok && attrs[attr] {
		v.reasons = append(v.reasons,
			v.rel+":"+itoa(line)+" calls "+target+"() directly instead of "+
				"through ctx (registers in the host, not in Hermes)")
		return
	}
	if strings.HasSuffix(module, "_registry") && (attr == "register" || attr == "register_provider") {
		v.reasons = append(v.reasons,
			v.rel+":"+itoa(line)+" calls "+target+"() directly instead of "+
				"through ctx (registers in the host, not in Hermes)")
	}
}

func (v *sourceVisitor) visitClassDef(node *pyast.ClassDef) {
	if !v.modelProvider {
		return
	}
	for _, item := range node.Body {
		fn, ok := item.(*pyast.FunctionDef)
		if !ok {
			continue
		}
		if string(fn.Name) != "create_client" {
			continue
		}
		v.reasons = append(v.reasons,
			v.rel+":"+itoa(v.lineOf(node))+" "+string(node.Name)+".create_client() returns a live SDK "+
				"client (model-provider profiles cross the host as data + methods)")
		return
	}
}

func cutLastDot(s string) (module, attr string, ok bool) {
	i := strings.LastIndexByte(s, '.')
	if i <= 0 || i == len(s)-1 {
		return "", "", false
	}
	return s[:i], s[i+1:], true
}

func itoa(n int) string {
	return strconv.Itoa(n)
}
