package server

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

// Official plugins.memory discovery leftovers ported for schema overlay:
// AST fallback when the first 8KB of __init__.py misses the cheap heuristic,
// cwd .hermes/plugins when HERMES_ENABLE_PROJECT_PLUGINS is truthy, and
// read-only hermes_agent.memory_providers pip entry-point names from local
// dist-info / egg-info. Live discover_plugins() stays leftover (executes
// plugin code).

func listDiscoveredMemoryProviderNames(profileHome string) []string {
	seen := map[string]bool{}
	var names []string
	add := func(list []string) {
		for _, name := range list {
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			names = append(names, name)
		}
	}
	add(scanMemoryProviderNames(pluginScanRoot(profileHome), profileHome))
	add(listProjectMemoryProviderNames())
	add(listMemoryEntryPointNames())
	sort.Strings(names)
	return names
}

func listProjectMemoryProviderNames() []string {
	if !hermesEnvEnabled("HERMES_ENABLE_PROJECT_PLUGINS") {
		return nil
	}
	cwd, err := os.Getwd()
	if err != nil || cwd == "" {
		return nil
	}
	root := filepath.Join(cwd, ".hermes", "plugins")
	// Containment root is cwd/.hermes so plugins stay under the opted-in tree.
	contain := filepath.Join(cwd, ".hermes")
	return scanMemoryProviderNames(root, contain)
}

func hermesEnvEnabled(name string) bool {
	// Official utils.env.TRUTHY_STRINGS / env_var_enabled.
	v := strings.TrimSpace(strings.ToLower(os.Getenv(name)))
	switch v {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func scanMemoryProviderNames(root, containHome string) []string {
	if root == "" {
		return nil
	}
	resolved, ok := resolveUnderRoot(root, containHome)
	if !ok {
		return nil
	}
	entries, err := os.ReadDir(resolved)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if name == "" || strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") {
			continue
		}
		child := filepath.Join(resolved, name)
		childResolved, ok := resolveUnderRoot(child, containHome)
		if !ok {
			continue
		}
		if !isMemoryProviderDir(childResolved) {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func isMemoryProviderDir(path string) bool {
	initFile := filepath.Join(path, "__init__.py")
	if !withinScanRoot(path, initFile) {
		return false
	}
	st, err := os.Lstat(initFile)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		return false
	}
	data, err := os.ReadFile(initFile)
	if err != nil {
		return false
	}
	head := data
	if len(head) > 8192 {
		head = head[:8192]
	}
	src := string(head)
	if strings.Contains(src, "register_memory_provider") || strings.Contains(src, "MemoryProvider") {
		return true
	}
	// Official: a miss in the first 8 KB falls back to AST parse of top-level *.py.
	return definesMemoryProvider(path)
}

// definesMemoryProvider is official _defines_memory_provider: parse (never
// import) top-level *.py for a register_memory_provider(...) call or a class
// that subclasses MemoryProvider. Docstrings/comments naming the contract do
// not count — this scanner skips comments and string literals first.
func definesMemoryProvider(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	var files []string
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".py") || strings.HasPrefix(name, ".") {
			continue
		}
		p := filepath.Join(dir, name)
		if !withinScanRoot(dir, p) {
			continue
		}
		st, err := os.Lstat(p)
		if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			continue
		}
		files = append(files, p)
	}
	sort.Strings(files)
	for _, p := range files {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		code := stripPythonCommentsAndStrings(string(data))
		if pythonHasRegisterMemoryProviderCall(code) || pythonHasMemoryProviderSubclass(code) {
			return true
		}
	}
	return false
}

func pythonHasRegisterMemoryProviderCall(code string) bool {
	const needle = "register_memory_provider"
	for i := 0; i < len(code); {
		j := strings.Index(code[i:], needle)
		if j < 0 {
			return false
		}
		j += i
		before := byte(0)
		if j > 0 {
			before = code[j-1]
		}
		afterIdx := j + len(needle)
		after := byte(0)
		if afterIdx < len(code) {
			after = code[afterIdx]
		}
		if isPythonIdentByte(before) || isPythonIdentByte(after) {
			i = afterIdx
			continue
		}
		rest := strings.TrimLeftFunc(code[afterIdx:], unicode.IsSpace)
		if strings.HasPrefix(rest, "(") {
			return true
		}
		i = afterIdx
	}
	return false
}

func pythonHasMemoryProviderSubclass(code string) bool {
	// Official ClassDef with a base whose id/attr is MemoryProvider (or an
	// ImportFrom asname of MemoryProvider). This cut recognizes MemoryProvider
	// bases and `import MemoryProvider as X` / `from ... import MemoryProvider as X`
	// aliases without executing code.
	aliases := map[string]bool{"MemoryProvider": true}
	collectMemoryProviderAliases(code, aliases)
	for name := range aliases {
		if pythonHasClassBase(code, name) {
			return true
		}
	}
	return false
}

func collectMemoryProviderAliases(code string, aliases map[string]bool) {
	// from ... import MemoryProvider as Alias
	// from ... import MemoryProvider
	// import MemoryProvider as Alias  (rare but cheap to accept)
	tokens := strings.FieldsFunc(code, func(r rune) bool {
		return unicode.IsSpace(r) || r == ',' || r == '(' || r == ')'
	})
	for i := 0; i < len(tokens); i++ {
		if tokens[i] != "import" {
			continue
		}
		// Walk forward for MemoryProvider [as Alias]
		for j := i + 1; j < len(tokens); j++ {
			t := tokens[j]
			if t == "from" || t == "class" || t == "def" {
				break
			}
			if t == "MemoryProvider" {
				if j+2 < len(tokens) && tokens[j+1] == "as" && isPythonIdent(tokens[j+2]) {
					aliases[tokens[j+2]] = true
				}
			}
		}
	}
}

func pythonHasClassBase(code, base string) bool {
	const classKW = "class"
	for i := 0; i < len(code); {
		j := strings.Index(code[i:], classKW)
		if j < 0 {
			return false
		}
		j += i
		before := byte(0)
		if j > 0 {
			before = code[j-1]
		}
		afterIdx := j + len(classKW)
		after := byte(0)
		if afterIdx < len(code) {
			after = code[afterIdx]
		}
		if isPythonIdentByte(before) || !unicode.IsSpace(rune(after)) {
			i = afterIdx
			continue
		}
		rest := code[afterIdx:]
		paren := strings.IndexByte(rest, '(')
		colon := strings.IndexByte(rest, ':')
		if paren < 0 || colon < 0 || paren > colon {
			i = afterIdx
			continue
		}
		bases := rest[paren+1 : colon]
		close := strings.LastIndexByte(bases, ')')
		if close >= 0 {
			bases = bases[:close]
		}
		for _, part := range strings.Split(bases, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			// pkg.MemoryProvider or bare MemoryProvider / alias
			if part == base || strings.HasSuffix(part, "."+base) {
				return true
			}
		}
		i = afterIdx
	}
	return false
}

func isPythonIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if i == 0 {
			if !(unicode.IsLetter(r) || r == '_') {
				return false
			}
			continue
		}
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_') {
			return false
		}
	}
	return true
}

func isPythonIdentByte(b byte) bool {
	return b == '_' || (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

// stripPythonCommentsAndStrings removes # comments and string/bytes literals so
// docstring/comment mentions of MemoryProvider do not satisfy the AST fallback.
func stripPythonCommentsAndStrings(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	rs := []rune(src)
	for i := 0; i < len(rs); {
		r := rs[i]
		if r == '#' {
			for i < len(rs) && rs[i] != '\n' {
				i++
			}
			continue
		}
		if r == '"' || r == '\'' {
			quote := r
			// Triple quote?
			if i+2 < len(rs) && rs[i+1] == quote && rs[i+2] == quote {
				i += 3
				for i < len(rs) {
					if rs[i] == '\\' {
						i += 2
						continue
					}
					if i+2 < len(rs) && rs[i] == quote && rs[i+1] == quote && rs[i+2] == quote {
						i += 3
						break
					}
					i++
				}
				b.WriteByte(' ')
				continue
			}
			i++
			for i < len(rs) {
				if rs[i] == '\\' {
					i += 2
					continue
				}
				if rs[i] == quote {
					i++
					break
				}
				if rs[i] == '\n' {
					break
				}
				i++
			}
			b.WriteByte(' ')
			continue
		}
		// bytes/f-string prefixes: rf""" / br' / f" / b'
		if (r == 'r' || r == 'R' || r == 'b' || r == 'B' || r == 'f' || r == 'F' || r == 'u' || r == 'U') && i+1 < len(rs) {
			j := i
			for j < len(rs) && (rs[j] == 'r' || rs[j] == 'R' || rs[j] == 'b' || rs[j] == 'B' || rs[j] == 'f' || rs[j] == 'F' || rs[j] == 'u' || rs[j] == 'U') {
				j++
			}
			if j < len(rs) && (rs[j] == '"' || rs[j] == '\'') {
				i = j
				continue
			}
		}
		b.WriteRune(r)
		i++
	}
	return b.String()
}
