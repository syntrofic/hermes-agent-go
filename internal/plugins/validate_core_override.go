package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	pyast "github.com/go-python/gpython/ast"
	"github.com/go-python/gpython/parser"
	"github.com/go-python/gpython/py"
)

// hermesTopLevel is official _hermes_top_level() for upstream v0.23.6
// (packages + root modules + MOVES heads + hermes_plugins − setup/conftest).
// Embedded so validate never walks a live Hermes checkout or ~/.hermes.
var hermesTopLevel = map[string]bool{
	"acp_adapter": true, "agent": true, "approval": true, "batch_runner": true,
	"bots": true, "browser": true, "cli": true, "cron": true, "evals": true,
	"gateway": true, "hermes_agent": true, "hermes_bootstrap": true,
	"hermes_cli": true, "hermes_constants": true, "hermes_constants_scratch": true,
	"hermes_constants_scratch_detach": true, "hermes_constants_scratch_stuck": true,
	"hermes_dir_acl": true, "hermes_logging": true, "hermes_platform": true,
	"hermes_plugins": true, "hermes_scope": true, "hermes_startup_watchdog": true,
	"hermes_state": true, "hermes_state_common": true, "hermes_state_loop_guard": true,
	"hermes_state_registry": true, "hermes_state_wal": true, "hermes_time": true,
	"hermes_yaml": true, "lineage_adoption": true, "model_tools": true,
	"persistence": true, "persistence_assembly": true, "plugins": true, "pm": true,
	"process_identity": true, "providers": true, "registration_lifecycle": true,
	"run_agent": true, "session_keys": true, "session_rescue": true,
	"session_retention": true, "session_rules": true, "speech": true,
	"sqlite_support": true, "storage_errors": true, "storage_limits": true,
	"storage_user_copy": true, "terminal_backends": true, "tests": true,
	"tools": true, "toolset_distributions": true, "toolsets": true,
	"trajectory_compressor": true, "tui_gateway": true, "utils": true,
}

var coreOverrideSkipDirs = map[string]bool{
	"tests": true, "test": true, "node_modules": true, ".git": true,
	"__pycache__": true, ".venv": true, "venv": true, "site-packages": true,
}

func isCoreOverrideTestFile(name string) bool {
	return strings.HasPrefix(name, "test_") || strings.HasSuffix(name, "_test.py") || name == "conftest.py"
}

func isCoreModuleName(name string, coreRoots map[string]bool) bool {
	if name == "" {
		return false
	}
	return coreRoots[strings.Split(name, ".")[0]]
}

func localPluginNames(pluginDir string) map[string]bool {
	names := map[string]bool{}
	_ = filepath.WalkDir(pluginDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(pluginDir, path)
		if err != nil || rel == "." {
			return nil
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		for _, p := range parts {
			if coreOverrideSkipDirs[p] {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		if d.IsDir() {
			names[d.Name()] = true
			return nil
		}
		if strings.HasSuffix(d.Name(), ".py") {
			names[strings.TrimSuffix(d.Name(), ".py")] = true
		}
		return nil
	})
	return names
}

type corePyMod struct {
	rel  string
	tree pyast.Mod
}

func listCoreOverridePython(pluginDir string) []string {
	var out []string
	_ = filepath.WalkDir(pluginDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if path != pluginDir && (coreOverrideSkipDirs[name] || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".py") || isCoreOverrideTestFile(name) {
			return nil
		}
		st, err := d.Info()
		if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			return nil
		}
		if !underDir(pluginDir, path) {
			return nil
		}
		rel, err := filepath.Rel(pluginDir, path)
		if err != nil {
			return nil
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	sort.Strings(out)
	return out
}

func parseCoreOverrideMods(pluginDir string) map[string]corePyMod {
	out := map[string]corePyMod{}
	for _, rel := range listCoreOverridePython(pluginDir) {
		abs := filepath.Join(pluginDir, filepath.FromSlash(rel))
		data, err := os.ReadFile(abs)
		if err != nil {
			continue
		}
		src := strings.TrimPrefix(string(data), "\ufeff")
		mod, err := parser.Parse(strings.NewReader(src), rel, py.ExecMode)
		if err != nil {
			continue
		}
		out[rel] = corePyMod{rel: rel, tree: mod}
	}
	return out
}

func moduleKeysForRel(rel string) []string {
	parts := strings.Split(strings.TrimSuffix(rel, ".py"), "/")
	if len(parts) > 0 && parts[len(parts)-1] == "__init__" {
		parts = parts[:len(parts)-1]
	}
	var keys []string
	for start := 0; start < len(parts); start++ {
		keys = append(keys, strings.Join(parts[start:], "."))
	}
	return keys
}

// runtimeCoreFiles is official _runtime_files (import closure of __init__.py + dashboard/).
func runtimeCoreFiles(files map[string]corePyMod, local map[string]bool) map[string]bool {
	byModule := map[string]map[string]bool{}
	for rel := range files {
		for _, key := range moduleKeysForRel(rel) {
			if byModule[key] == nil {
				byModule[key] = map[string]bool{}
			}
			byModule[key][rel] = true
		}
	}
	resolve := func(rel string, node pyast.Ast) map[string]bool {
		found := map[string]bool{}
		var names []string
		switch n := node.(type) {
		case *pyast.Import:
			for _, a := range n.Names {
				names = append(names, string(a.Name))
			}
		case *pyast.ImportFrom:
			if n.Level > 0 {
				parent := strings.Split(rel, "/")
				if len(parent) > 0 {
					parent = parent[:len(parent)-1]
				}
				cut := n.Level - 1
				if cut > len(parent) {
					cut = len(parent)
				}
				base := parent[:len(parent)-cut]
				prefix := strings.Join(base, ".")
				mod := string(n.Module)
				if mod != "" {
					if prefix != "" {
						prefix = prefix + "." + mod
					} else {
						prefix = mod
					}
				}
				prefix = strings.Trim(prefix, ".")
				names = append(names, prefix)
				for _, a := range n.Names {
					names = append(names, strings.Trim(prefix+"."+string(a.Name), "."))
				}
			} else if string(n.Module) != "" {
				mod := string(n.Module)
				names = append(names, mod)
				for _, a := range n.Names {
					names = append(names, mod+"."+string(a.Name))
				}
			}
		}
		for _, name := range names {
			top := strings.Split(name, ".")[0]
			isRel := false
			if n, ok := node.(*pyast.ImportFrom); ok && n.Level > 0 {
				isRel = true
			}
			if isRel || local[top] {
				for r := range byModule[name] {
					found[r] = true
				}
			}
		}
		return found
	}

	seen := map[string]bool{}
	var stack []string
	for rel := range files {
		if rel == "__init__.py" {
			stack = append(stack, rel)
			continue
		}
		parts := strings.Split(rel, "/")
		if len(parts) == 2 && parts[0] == "dashboard" {
			stack = append(stack, rel)
		}
	}
	for len(stack) > 0 {
		rel := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[rel] {
			continue
		}
		seen[rel] = true
		mod, ok := files[rel]
		if !ok {
			continue
		}
		deferFunc := func() { recover() }
		func() {
			defer deferFunc()
			pyast.Walk(mod.tree, func(n pyast.Ast) bool {
				switch n.(type) {
				case *pyast.Import, *pyast.ImportFrom:
					for r := range resolve(rel, n) {
						if !seen[r] {
							stack = append(stack, r)
						}
					}
				}
				return true
			})
		}()
	}
	return seen
}

func dottedExpr(node pyast.Expr) string {
	switch n := node.(type) {
	case *pyast.Name:
		return string(n.Id)
	case *pyast.Attribute:
		base := dottedExpr(n.Value)
		if base == "" {
			return string(n.Attr)
		}
		return base + "." + string(n.Attr)
	default:
		return ""
	}
}

func callName(node *pyast.Call) string {
	return dottedExpr(node.Func)
}

func strLiteral(expr pyast.Expr) (string, bool) {
	switch n := expr.(type) {
	case *pyast.Str:
		return string(n.S), true
	default:
		return "", false
	}
}

func indexStr(slice pyast.Slicer) (string, bool) {
	idx, ok := slice.(*pyast.Index)
	if !ok {
		return "", false
	}
	return strLiteral(idx.Value)
}

func collectImportTaint(tree pyast.Mod, coreRoots map[string]bool) map[string]bool {
	tainted := map[string]bool{}
	defer func() { recover() }()
	pyast.Walk(tree, func(n pyast.Ast) bool {
		switch t := n.(type) {
		case *pyast.Import:
			for _, a := range t.Names {
				name := string(a.Name)
				if !isCoreModuleName(name, coreRoots) {
					continue
				}
				bind := name
				if a.AsName != "" {
					bind = string(a.AsName)
				}
				tainted[strings.Split(bind, ".")[0]] = true
			}
		case *pyast.ImportFrom:
			if t.Level != 0 {
				return true
			}
			mod := string(t.Module)
			if !isCoreModuleName(mod, coreRoots) {
				return true
			}
			for _, a := range t.Names {
				bind := string(a.Name)
				if a.AsName != "" {
					bind = string(a.AsName)
				}
				tainted[bind] = true
			}
		}
		return true
	})
	return tainted
}

var coreMutators = map[string]bool{
	"append": true, "extend": true, "insert": true, "remove": true, "pop": true,
	"clear": true, "update": true, "setdefault": true, "add": true, "discard": true, "popitem": true,
}

func isCoreExpr(node pyast.Expr, tainted, coreRoots map[string]bool, calls bool) bool {
	switch n := node.(type) {
	case *pyast.Name:
		return tainted[string(n.Id)]
	case *pyast.Attribute:
		return isCoreExpr(n.Value, tainted, coreRoots, calls)
	case *pyast.Subscript:
		if dottedExpr(n.Value) == "sys.modules" {
			if s, ok := indexStr(n.Slice); ok {
				return isCoreModuleName(s, coreRoots)
			}
			return false
		}
		return isCoreExpr(n.Value, tainted, coreRoots, calls)
	case *pyast.Call:
		if calls && isCoreExpr(n.Func, tainted, coreRoots, calls) {
			return true
		}
		return false
	case *pyast.Tuple:
		for _, e := range n.Elts {
			if isCoreExpr(e, tainted, coreRoots, calls) {
				return true
			}
		}
	case *pyast.List:
		for _, e := range n.Elts {
			if isCoreExpr(e, tainted, coreRoots, calls) {
				return true
			}
		}
	}
	return false
}

func boundNames(targets []pyast.Expr) []string {
	var names []string
	for _, t := range targets {
		for _, x := range expandTargets(t) {
			if n, ok := x.(*pyast.Name); ok {
				names = append(names, string(n.Id))
			}
		}
	}
	return names
}

// collectTaint is import taint plus assignment taint with calls=True (core-returning calls).
func collectTaint(tree pyast.Mod, coreRoots map[string]bool) map[string]bool {
	tainted := collectImportTaint(tree, coreRoots)
	for round := 0; round < 4; round++ {
		before := len(tainted)
		func() {
			defer func() { recover() }()
			pyast.Walk(tree, func(n pyast.Ast) bool {
				switch t := n.(type) {
				case *pyast.Assign:
					if t.Value != nil && isCoreExpr(t.Value, tainted, coreRoots, true) {
						for _, name := range boundNames(t.Targets) {
							tainted[name] = true
						}
					}
				case *pyast.For:
					if t.Iter != nil && isCoreExpr(t.Iter, tainted, coreRoots, true) {
						for _, name := range boundNames([]pyast.Expr{t.Target}) {
							tainted[name] = true
						}
					}
				}
				return true
			})
		}()
		if len(tainted) == before {
			break
		}
	}
	return tainted
}

func renderExpr(node pyast.Expr) string {
	switch n := node.(type) {
	case *pyast.Name:
		return string(n.Id)
	case *pyast.Attribute:
		return renderExpr(n.Value) + "." + string(n.Attr)
	case *pyast.Subscript:
		return renderExpr(n.Value) + "[...]"
	case *pyast.Call:
		return renderExpr(n.Func) + "()"
	default:
		return "<core>"
	}
}

func hasPrivateSegment(node pyast.Expr) bool {
	cur := node
	for cur != nil {
		switch n := cur.(type) {
		case *pyast.Attribute:
			if strings.HasPrefix(string(n.Attr), "_") {
				return true
			}
			cur = n.Value
		case *pyast.Subscript:
			cur = n.Value
		case *pyast.Call:
			cur = n.Func
		default:
			return false
		}
	}
	return false
}

func hasMutatorCall(node pyast.Expr) bool {
	cur := node
	for cur != nil {
		switch n := cur.(type) {
		case *pyast.Call:
			if attr, ok := n.Func.(*pyast.Attribute); ok && coreMutators[string(attr.Attr)] {
				return true
			}
			cur = n.Func
		case *pyast.Attribute:
			cur = n.Value
		case *pyast.Subscript:
			cur = n.Value
		default:
			return false
		}
	}
	return false
}

func privateCoreState(node pyast.Expr, tainted, coreRoots map[string]bool) bool {
	return hasPrivateSegment(node) && isCoreExpr(node, tainted, coreRoots, true)
}

type helperIndexTable map[string]map[int]bool

func addHelperIndex(table helperIndexTable, name string, index int) {
	if table[name] == nil {
		table[name] = map[int]bool{}
	}
	table[name][index] = true
}

func helperKey(call *pyast.Call) string {
	name := callName(call)
	if i := strings.LastIndex(name, "."); i >= 0 {
		return name[i+1:]
	}
	return name
}

// Official _CONTAINER_CTORS / _NAMESPACE_ESCAPES (plugin_validate_core_override.py).
var containerCtors = map[string]bool{"set": true, "dict": true, "list": true, "frozenset": true}

var namespaceEscapes = map[string]bool{
	"globals": true, "locals": true, "vars": true, "exec": true, "eval": true,
	"builtins": true, "__builtins__": true, "__dict__": true, "__setattr__": true,
	"__globals__": true, "_getframe": true, "currentframe": true,
	"f_locals": true, "f_globals": true, "ctypes": true,
}

// containerVet is per-module receiver exemption from official _vet_containers.
type containerVet struct {
	reboundCtors map[string]bool
	containers   map[string]bool
}

func allContainerCtors() map[string]bool {
	out := map[string]bool{}
	for k := range containerCtors {
		out[k] = true
	}
	return out
}

func emptyContainerVet() containerVet {
	return containerVet{reboundCtors: map[string]bool{}, containers: map[string]bool{}}
}

// bindingPair mirrors official _bindings plain name=value pairs (else value unset).
type bindingPair struct {
	name  string
	value pyast.Expr // set only for plain Name = value
	plain bool
}

func collectModuleBindings(tree pyast.Mod) (pairs []bindingPair, names map[string]bool) {
	names = map[string]bool{}
	addName := func(n string) {
		if n != "" {
			names[n] = true
		}
	}
	plainPtr := map[*pyast.Name]bool{}
	defer func() { recover() }()
	pyast.Walk(tree, func(n pyast.Ast) bool {
		if x, ok := n.(*pyast.Assign); ok {
			for _, t := range x.Targets {
				if name, ok := t.(*pyast.Name); ok {
					plainPtr[name] = true
					pairs = append(pairs, bindingPair{name: string(name.Id), value: x.Value, plain: true})
					addName(string(name.Id))
				}
			}
		}
		return true
	})
	pyast.Walk(tree, func(n pyast.Ast) bool {
		switch x := n.(type) {
		case *pyast.Name:
			if x.Ctx != pyast.Load && !plainPtr[x] {
				pairs = append(pairs, bindingPair{name: string(x.Id)})
				addName(string(x.Id))
			}
		case *pyast.Import:
			for _, a := range x.Names {
				nm := string(a.AsName)
				if nm == "" {
					nm = strings.Split(string(a.Name), ".")[0]
				}
				pairs = append(pairs, bindingPair{name: nm})
				addName(nm)
			}
		case *pyast.ImportFrom:
			for _, a := range x.Names {
				nm := string(a.AsName)
				if nm == "" {
					nm = strings.Split(string(a.Name), ".")[0]
				}
				pairs = append(pairs, bindingPair{name: nm})
				addName(nm)
			}
		case *pyast.FunctionDef:
			addName(string(x.Name))
			pairs = append(pairs, bindingPair{name: string(x.Name)})
			if x.Args != nil {
				for _, a := range x.Args.Args {
					pairs = append(pairs, bindingPair{name: string(a.Arg)})
					addName(string(a.Arg))
				}
			}
		case *pyast.ClassDef:
			addName(string(x.Name))
			pairs = append(pairs, bindingPair{name: string(x.Name)})
		case *pyast.Global:
			for _, nm := range x.Names {
				s := string(nm)
				pairs = append(pairs, bindingPair{name: s})
				addName(s)
			}
		case *pyast.Nonlocal:
			for _, nm := range x.Names {
				s := string(nm)
				pairs = append(pairs, bindingPair{name: s})
				addName(s)
			}
		case *pyast.ExceptHandler:
			if x.Name != "" {
				pairs = append(pairs, bindingPair{name: string(x.Name)})
				addName(string(x.Name))
			}
		}
		return true
	})
	return pairs, names
}

func namespaceEscapesInModules(modules map[string]corePyMod, runtime map[string]bool) (dynamic bool, written map[string]bool) {
	written = map[string]bool{}
	for rel := range runtime {
		mod, ok := modules[rel]
		if !ok {
			continue
		}
		escaped := false
		func() {
			defer func() { recover() }()
			pyast.Walk(mod.tree, func(n pyast.Ast) bool {
				switch x := n.(type) {
				case *pyast.Name:
					if namespaceEscapes[string(x.Id)] {
						escaped = true
						return false
					}
				case *pyast.Attribute:
					if namespaceEscapes[string(x.Attr)] {
						escaped = true
						return false
					}
					if x.Ctx != pyast.Load {
						written[string(x.Attr)] = true
					}
				case *pyast.Import, *pyast.ImportFrom:
					var aliases []*pyast.Alias
					switch t := n.(type) {
					case *pyast.Import:
						aliases = t.Names
					case *pyast.ImportFrom:
						aliases = t.Names
					}
					for _, a := range aliases {
						head := strings.Split(string(a.Name), ".")[0]
						if namespaceEscapes[head] {
							escaped = true
							return false
						}
					}
				case *pyast.Call:
					cn := callName(x)
					if (cn == "setattr" || cn == "delattr") && len(x.Args) > 1 {
						if _, ok := strLiteral(x.Args[1]); !ok {
							escaped = true
							return false
						}
						if s, ok := strLiteral(x.Args[1]); ok {
							written[s] = true
						}
					}
				}
				return true
			})
		}()
		if escaped {
			return true, written
		}
	}
	return false, written
}

func isContainerExpr(node pyast.Expr, reboundCtors map[string]bool) bool {
	switch n := node.(type) {
	case *pyast.List, *pyast.Dict, *pyast.Set, *pyast.ListComp, *pyast.DictComp, *pyast.SetComp:
		return true
	case *pyast.Call:
		if name, ok := n.Func.(*pyast.Name); ok {
			id := string(name.Id)
			if containerCtors[id] && !reboundCtors[id] {
				return true
			}
		}
	}
	return false
}

func vetContainers(modules map[string]corePyMod, runtime map[string]bool) map[string]containerVet {
	out := map[string]containerVet{}
	dynamic, written := namespaceEscapesInModules(modules, runtime)
	for rel := range runtime {
		mod, ok := modules[rel]
		if !ok {
			continue
		}
		pairs, names := collectModuleBindings(mod.tree)
		star := dynamic || names["*"]
		vet := containerVet{reboundCtors: map[string]bool{}, containers: map[string]bool{}}
		if star {
			vet.reboundCtors = allContainerCtors()
			out[rel] = vet
			continue
		}
		for ctor := range containerCtors {
			if names[ctor] || written[ctor] {
				vet.reboundCtors[ctor] = true
			}
		}
		bad := map[string]bool{}
		for _, p := range pairs {
			if !p.plain || p.value == nil || !isContainerExpr(p.value, vet.reboundCtors) {
				bad[p.name] = true
			}
		}
		// Official: containers = names - bad - written
		for name := range names {
			if bad[name] || written[name] || name == "*" {
				continue
			}
			vet.containers[name] = true
		}
		out[rel] = vet
	}
	return out
}

func helperIndices(table helperIndexTable, call *pyast.Call, vet containerVet) []int {
	if table == nil {
		return nil
	}
	if attr, ok := call.Func.(*pyast.Attribute); ok {
		// Official: container display/ctor, or Name in module containers, is not a plugin helper.
		if isContainerExpr(attr.Value, vet.reboundCtors) {
			return nil
		}
		if name, ok := attr.Value.(*pyast.Name); ok && vet.containers[string(name.Id)] {
			return nil
		}
	}
	idxs := table[helperKey(call)]
	if len(idxs) == 0 {
		return nil
	}
	var out []int
	for i := range idxs {
		out = append(out, i)
	}
	sort.Ints(out)
	return out
}

func functionParams(fn *pyast.FunctionDef, isMethod bool) []string {
	if fn.Args == nil {
		return nil
	}
	var params []string
	for _, a := range fn.Args.Args {
		params = append(params, string(a.Arg))
	}
	offset := 0
	if isMethod && len(params) > 0 {
		offset = 1
	}
	if offset >= len(params) {
		return nil
	}
	return params[offset:]
}

func isStaticmethod(fn *pyast.FunctionDef) bool {
	for _, d := range fn.DecoratorList {
		switch x := d.(type) {
		case *pyast.Name:
			if string(x.Id) == "staticmethod" {
				return true
			}
		case *pyast.Attribute:
			if string(x.Attr) == "staticmethod" {
				return true
			}
		}
	}
	return false
}

func paramRebinds(body []pyast.Stmt, param string) bool {
	tainted := map[string]bool{param: true}
	coreRoots := map[string]bool{} // unused for param-only direct rebinds
	found := false
	defer func() { recover() }()
	for _, stmt := range body {
		pyast.Walk(stmt, func(n pyast.Ast) bool {
			// Direct rebinds only (derived empty → skip private mutator path inside rebindHits).
			for _, h := range rebindHitsDirect(n, tainted, coreRoots) {
				_ = h
				found = true
				return false
			}
			return true
		})
		if found {
			return true
		}
	}
	return found
}

func paramPrivateMutates(body []pyast.Stmt, param string) bool {
	tainted := map[string]bool{param: true}
	coreRoots := map[string]bool{}
	found := false
	defer func() { recover() }()
	for _, stmt := range body {
		pyast.Walk(stmt, func(n pyast.Ast) bool {
			if len(privateMutations(n, tainted, coreRoots, nil, emptyContainerVet())) > 0 {
				found = true
				return false
			}
			return true
		})
		if found {
			return true
		}
	}
	return found
}

func summariseHelpers(modules map[string]corePyMod, runtime map[string]bool) (patchers, mutators helperIndexTable) {
	patchers = helperIndexTable{}
	mutators = helperIndexTable{}
	for rel := range runtime {
		mod, ok := modules[rel]
		if !ok {
			continue
		}
		func() {
			defer func() { recover() }()
			var walk func(body []pyast.Stmt, inClass bool)
			walk = func(body []pyast.Stmt, inClass bool) {
				for _, stmt := range body {
					switch s := stmt.(type) {
					case *pyast.FunctionDef:
						method := inClass && !isStaticmethod(s)
						params := functionParams(s, method)
						for index, param := range params {
							if paramRebinds(s.Body, param) {
								addHelperIndex(patchers, string(s.Name), index)
							}
							if paramPrivateMutates(s.Body, param) {
								addHelperIndex(mutators, string(s.Name), index)
							}
						}
						// Nested defs are their own helpers.
						walk(s.Body, false)
					case *pyast.ClassDef:
						walk(s.Body, true)
					case *pyast.If:
						walk(s.Body, inClass)
						walk(s.Orelse, inClass)
					case *pyast.For:
						walk(s.Body, inClass)
						walk(s.Orelse, inClass)
					case *pyast.While:
						walk(s.Body, inClass)
						walk(s.Orelse, inClass)
					case *pyast.With:
						walk(s.Body, inClass)
					case *pyast.Try:
						walk(s.Body, inClass)
						walk(s.Orelse, inClass)
						walk(s.Finalbody, inClass)
						for _, h := range s.Handlers {
							walk(h.Body, inClass)
						}
					}
				}
			}
			if m, ok := mod.tree.(*pyast.Module); ok {
				walk(m.Body, false)
			}
		}()
	}
	return patchers, mutators
}

// rebindHitsDirect is direct sinks only (no private mutators, no helper tables).
func rebindHitsDirect(node pyast.Ast, tainted, coreRoots map[string]bool) []string {
	var hits []string
	var targets []pyast.Expr
	switch n := node.(type) {
	case *pyast.Assign:
		targets = n.Targets
	case *pyast.AugAssign:
		targets = []pyast.Expr{n.Target}
	case *pyast.Delete:
		targets = n.Targets
	case *pyast.Call:
		name := callName(n)
		base := name
		if i := strings.LastIndex(name, "."); i >= 0 {
			base = name[i+1:]
		}
		if (name == "setattr" || name == "delattr") && len(n.Args) > 0 && isCoreExpr(n.Args[0], tainted, coreRoots, false) {
			arg := dottedExpr(n.Args[0])
			if arg == "" {
				arg = "<core>"
			}
			hits = append(hits, fmt.Sprintf("%s(%s, ...)", name, arg))
		} else if strings.HasSuffix(name, "patch.object") && len(n.Args) > 0 && isCoreExpr(n.Args[0], tainted, coreRoots, false) {
			arg := dottedExpr(n.Args[0])
			if arg == "" {
				arg = "<core>"
			}
			hits = append(hits, fmt.Sprintf("patch.object(%s, ...)", arg))
		} else if base == "patch" && len(n.Args) > 0 {
			if s, ok := strLiteral(n.Args[0]); ok && isCoreModuleName(s, coreRoots) {
				hits = append(hits, fmt.Sprintf("patch('%s')", s))
			}
		}
		return hits
	}
	for _, target := range targets {
		for _, t := range expandTargets(target) {
			switch x := t.(type) {
			case *pyast.Attribute:
				if isCoreExpr(x.Value, tainted, coreRoots, false) {
					d := dottedExpr(x)
					if d == "" {
						d = string(x.Attr)
					}
					hits = append(hits, d)
				}
			case *pyast.Subscript:
				if dottedExpr(x.Value) == "sys.modules" {
					if s, ok := indexStr(x.Slice); ok && isCoreModuleName(s, coreRoots) {
						hits = append(hits, fmt.Sprintf("sys.modules['%s']", s))
					}
				} else if attr, ok := x.Value.(*pyast.Attribute); ok && isCoreExpr(attr.Value, tainted, coreRoots, false) {
					d := dottedExpr(attr)
					if d == "" {
						d = string(attr.Attr)
					}
					hits = append(hits, d+"[...]")
				}
			}
		}
	}
	return hits
}

func privateMutations(node pyast.Ast, tainted, coreRoots map[string]bool, mutators helperIndexTable, vet containerVet) []string {
	var hits []string
	switch n := node.(type) {
	case *pyast.Call:
		if attr, ok := n.Func.(*pyast.Attribute); ok && coreMutators[string(attr.Attr)] {
			if privateCoreState(attr.Value, tainted, coreRoots) && !hasMutatorCall(attr.Value) {
				hits = append(hits, renderExpr(n.Func)+"(...)")
			}
		}
		for _, index := range helperIndices(mutators, n, vet) {
			if index < len(n.Args) && isCoreExpr(n.Args[index], tainted, coreRoots, true) {
				arg := dottedExpr(n.Args[index])
				if arg == "" {
					arg = "<core>"
				}
				hits = append(hits, fmt.Sprintf("%s(%s, ...)", callName(n), arg))
			}
		}
	case *pyast.Assign, *pyast.AugAssign, *pyast.Delete:
		var targets []pyast.Expr
		switch t := n.(type) {
		case *pyast.Assign:
			targets = t.Targets
		case *pyast.AugAssign:
			targets = []pyast.Expr{t.Target}
		case *pyast.Delete:
			targets = t.Targets
		}
		for _, target := range targets {
			for _, x := range expandTargets(target) {
				if sub, ok := x.(*pyast.Subscript); ok && privateCoreState(sub, tainted, coreRoots) {
					hits = append(hits, renderExpr(sub))
				}
			}
		}
	}
	return hits
}

func expandTargets(target pyast.Expr) []pyast.Expr {
	switch t := target.(type) {
	case *pyast.Tuple:
		var out []pyast.Expr
		for _, e := range t.Elts {
			out = append(out, expandTargets(e)...)
		}
		return out
	case *pyast.List:
		var out []pyast.Expr
		for _, e := range t.Elts {
			out = append(out, expandTargets(e)...)
		}
		return out
	default:
		return []pyast.Expr{target}
	}
}

func rebindHits(node pyast.Ast, tainted, coreRoots map[string]bool, patchers, mutators helperIndexTable, vet containerVet) []string {
	var hits []string
	var targets []pyast.Expr
	switch n := node.(type) {
	case *pyast.Assign:
		targets = n.Targets
	case *pyast.AugAssign:
		targets = []pyast.Expr{n.Target}
	case *pyast.Delete:
		targets = n.Targets
	case *pyast.Call:
		name := callName(n)
		base := name
		if i := strings.LastIndex(name, "."); i >= 0 {
			base = name[i+1:]
		}
		if (name == "setattr" || name == "delattr") && len(n.Args) > 0 && isCoreExpr(n.Args[0], tainted, coreRoots, false) {
			arg := dottedExpr(n.Args[0])
			if arg == "" {
				arg = "<core>"
			}
			hits = append(hits, fmt.Sprintf("%s(%s, ...)", name, arg))
		} else if strings.HasSuffix(name, "patch.object") && len(n.Args) > 0 && isCoreExpr(n.Args[0], tainted, coreRoots, false) {
			arg := dottedExpr(n.Args[0])
			if arg == "" {
				arg = "<core>"
			}
			hits = append(hits, fmt.Sprintf("patch.object(%s, ...)", arg))
		} else if base == "patch" && len(n.Args) > 0 {
			if s, ok := strLiteral(n.Args[0]); ok && isCoreModuleName(s, coreRoots) {
				hits = append(hits, fmt.Sprintf("patch('%s')", s))
			}
		}
		for _, index := range helperIndices(patchers, n, vet) {
			if index < len(n.Args) && isCoreExpr(n.Args[index], tainted, coreRoots, false) {
				arg := dottedExpr(n.Args[index])
				if arg == "" {
					arg = "<core>"
				}
				hits = append(hits, fmt.Sprintf("%s(%s, ...)", callName(n), arg))
			}
		}
		seen := map[string]bool{}
		for _, h := range hits {
			seen[h] = true
		}
		for _, h := range privateMutations(n, tainted, coreRoots, mutators, vet) {
			if !seen[h] {
				hits = append(hits, h)
				seen[h] = true
			}
		}
		return hits
	}
	for _, target := range targets {
		for _, t := range expandTargets(target) {
			switch x := t.(type) {
			case *pyast.Attribute:
				if isCoreExpr(x.Value, tainted, coreRoots, false) {
					d := dottedExpr(x)
					if d == "" {
						d = string(x.Attr)
					}
					hits = append(hits, d)
				}
			case *pyast.Subscript:
				if dottedExpr(x.Value) == "sys.modules" {
					if s, ok := indexStr(x.Slice); ok && isCoreModuleName(s, coreRoots) {
						hits = append(hits, fmt.Sprintf("sys.modules['%s']", s))
					}
				} else if attr, ok := x.Value.(*pyast.Attribute); ok && isCoreExpr(attr.Value, tainted, coreRoots, false) {
					d := dottedExpr(attr)
					if d == "" {
						d = string(attr.Attr)
					}
					hits = append(hits, d+"[...]")
				}
			}
		}
	}
	seen := map[string]bool{}
	for _, h := range hits {
		seen[h] = true
	}
	for _, h := range privateMutations(node, tainted, coreRoots, mutators, vet) {
		if !seen[h] {
			hits = append(hits, h)
			seen[h] = true
		}
	}
	return hits
}

func stmtLine(n pyast.Ast) int {
	if s, ok := n.(pyast.Stmt); ok {
		if ln := s.GetLineno(); ln > 0 {
			return ln
		}
	}
	return 0
}

func coreOverrideFindings(pluginDir string) []string {
	files := parseCoreOverrideMods(pluginDir)
	if len(files) == 0 {
		return nil
	}
	local := localPluginNames(pluginDir)
	coreRoots := map[string]bool{}
	for k := range hermesTopLevel {
		if !local[k] {
			coreRoots[k] = true
		}
	}
	runtime := runtimeCoreFiles(files, local)
	patchers, mutators := summariseHelpers(files, runtime)
	vets := vetContainers(files, runtime)
	type hit struct {
		rel, target string
		line        int
	}
	var found []hit
	seen := map[string]bool{}
	for rel := range runtime {
		mod, ok := files[rel]
		if !ok {
			continue
		}
		vet := vets[rel]
		if vet.reboundCtors == nil {
			vet = emptyContainerVet()
		}
		tainted := collectTaint(mod.tree, coreRoots)
		func() {
			defer func() { recover() }()
			pyast.Walk(mod.tree, func(n pyast.Ast) bool {
				for _, target := range rebindHits(n, tainted, coreRoots, patchers, mutators, vet) {
					line := stmtLine(n)
					key := fmt.Sprintf("%s|%d|%s", rel, line, target)
					if seen[key] {
						continue
					}
					seen[key] = true
					found = append(found, hit{rel: rel, line: line, target: target})
				}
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
		return found[i].target < found[j].target
	})
	out := make([]string, 0, len(found))
	for _, h := range found {
		out = append(out, fmt.Sprintf("%s (%s:%d)", h.target, h.rel, h.line))
	}
	return out
}

// checkCoreOverride is official check_core_override subset: import+assignment taint,
// direct rebind sinks, private-state mutators, param-patcher/mutator helpers,
// and namespace-escape / container-vet receiver exemptions.
func checkCoreOverride(report *ValidationReport, pluginDir string) {
	hits := coreOverrideFindings(pluginDir)
	detail := "no runtime rebinds of Hermes core"
	if len(hits) > 0 {
		limit := 8
		shown := hits
		if len(shown) > limit {
			shown = hits[:limit]
		}
		detail = "rebinds Hermes core at runtime (use a public hook, middleware or provider profile): " +
			strings.Join(shown, "; ")
		if len(hits) > limit {
			detail += fmt.Sprintf(" (+%d more)", len(hits)-limit)
		}
	}
	report.add("no core override", len(hits) == 0, detail)
}
