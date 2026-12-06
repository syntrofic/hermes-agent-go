// Package codingctx ports the workspace detection half of official
// agent/coding_context.py (v0.23.6): workspace roots and ProjectFacts, the
// single source of truth the system prompt, project.facts and the
// verification ledger share.
package codingctx

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ProjectMarkers is official _PROJECT_MARKERS.
var ProjectMarkers = []string{
	"pyproject.toml", "setup.py", "setup.cfg", "requirements.txt", "package.json", "tsconfig.json", "deno.json",
	"Cargo.toml", "go.mod", "pom.xml", "build.gradle", "build.gradle.kts", "Gemfile", "composer.json", "mix.exs",
	"pubspec.yaml", "CMakeLists.txt", "Makefile", "Dockerfile", "AGENTS.md", "CLAUDE.md", ".cursorrules",
}

// ContextFiles is official _CONTEXT_FILES.
var ContextFiles = []string{"AGENTS.md", "CLAUDE.md", ".cursorrules"}

var pyLockfiles = [][2]string{{"uv.lock", "uv"}, {"poetry.lock", "poetry"}, {"Pipfile.lock", "pipenv"}}
var jsLockfiles = [][2]string{{"pnpm-lock.yaml", "pnpm"}, {"bun.lockb", "bun"}, {"bun.lock", "bun"}, {"yarn.lock", "yarn"}, {"package-lock.json", "npm"}}
var verifyTargets = []string{"test", "tests", "lint", "typecheck", "check", "build", "fmt", "format"}

const (
	maxVerifyCommands = 8
	maxFactFileBytes  = 256 * 1024
)

// ProjectFacts is official ProjectFacts.
type ProjectFacts struct {
	Manifests       []string
	PackageManagers []string
	VerifyCommands  []string
	ContextFiles    []string
}

// FactsJSON is the project_facts_for dict (camelCase wire keys).
type FactsJSON struct {
	Root            string   `json:"root"`
	Manifests       []string `json:"manifests"`
	PackageManagers []string `json:"packageManagers"`
	VerifyCommands  []string `json:"verifyCommands"`
	ContextFiles    []string `json:"contextFiles"`
}

// ErrPython stands for a Python exception the official helper lets escape
// (callers such as project.facts map it to null).
var ErrPython = errors.New("python exception")

// Resolve is pathlib.Path.resolve() (strict=False): absolute, symlinks of the
// existing prefix resolved, the missing tail appended lexically.
func Resolve(p string) string {
	if !filepath.IsAbs(p) {
		if wd, err := os.Getwd(); err == nil {
			p = filepath.Join(wd, p)
		}
	}
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	dir, base := filepath.Split(p)
	dir = filepath.Clean(dir)
	if dir == p {
		return p
	}
	return filepath.Join(Resolve(dir), base)
}

func expandUser(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if h := os.Getenv("HOME"); h != "" {
			return h + p[1:]
		}
	}
	return p
}

func isDir(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() }
func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}
func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// ResolveAgentCwd is official runtime_cwd.resolve_agent_cwd (no session
// override): TERMINAL_CWD when it names a directory, else the launch dir.
func ResolveAgentCwd() string {
	if raw := strings.TrimSpace(os.Getenv("TERMINAL_CWD")); raw != "" {
		if p := expandUser(raw); isDir(p) {
			return p
		}
	}
	wd, _ := os.Getwd()
	return wd
}

func resolveCwd(cwd string) string {
	if cwd != "" {
		return expandUser(cwd)
	}
	return ResolveAgentCwd()
}

func ancestors(p string) []string {
	out := []string{p}
	for {
		parent := filepath.Dir(p)
		if parent == p {
			return out
		}
		out = append(out, parent)
		p = parent
	}
}

func gitRoot(cwd string) string {
	for _, p := range ancestors(Resolve(cwd)) {
		if exists(filepath.Join(p, ".git")) {
			return p
		}
	}
	return ""
}

func markerRoot(cwd string) string {
	skip := map[string]bool{}
	if h := os.Getenv("HOME"); h != "" {
		skip[Resolve(h)] = true
	}
	skip[Resolve(os.TempDir())] = true
	anc := ancestors(Resolve(cwd))
	if len(anc) > 7 {
		anc = anc[:7]
	}
	for _, p := range anc {
		if skip[p] {
			continue
		}
		for _, m := range ProjectMarkers {
			if exists(filepath.Join(p, m)) {
				return p
			}
		}
	}
	return ""
}

// WorkspaceRoots is official _workspace_roots: (git root, workspace root).
func WorkspaceRoots(cwd string) (string, string) {
	resolved := resolveCwd(cwd)
	g := gitRoot(resolved)
	if g != "" {
		return g, g
	}
	return "", markerRoot(resolved)
}

// readSmall is official _read_small (utf-8-sig, errors=replace).
func readSmall(p string) string {
	st, err := os.Stat(p)
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxFactFileBytes {
		return ""
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	if utf8.Valid(b) {
		return string(b)
	}
	return strings.ToValidUTF8(string(b), "\ufffd")
}

// scriptsContain is Python `name in scripts` over json.loads(...).get("scripts") or {}.
func scriptsContain(scripts any, name string) (bool, error) {
	switch s := scripts.(type) {
	case map[string]any:
		_, ok := s[name]
		return ok, nil
	case []any:
		for _, e := range s {
			if v, ok := e.(string); ok && v == name {
				return true, nil
			}
		}
		return false, nil
	case string:
		return strings.Contains(s, name), nil
	}
	return false, ErrPython // TypeError: argument of type 'int'/'float'/'bool' is not iterable
}

func packageScripts(root string) any {
	text := readSmall(filepath.Join(root, "package.json"))
	if text == "" {
		text = "{}"
	}
	var v any
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil || dec.More() {
		return map[string]any{} // JSONDecodeError
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return map[string]any{} // AttributeError: no .get
	}
	s := obj["scripts"]
	if !pyTruthy(s) {
		return map[string]any{}
	}
	return s
}

func pyTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	case json.Number:
		f, err := x.Float64()
		return err != nil || f != 0
	}
	return true
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// DetectProjectFacts is official detect_project_facts.
func DetectProjectFacts(root string) (ProjectFacts, error) {
	verify := []string{}
	if isFile(filepath.Join(root, "scripts", "run_tests.sh")) {
		verify = append(verify, "scripts/run_tests.sh")
	}
	if isFile(filepath.Join(root, "package.json")) {
		scripts := packageScripts(root)
		pm := "npm"
		for _, l := range jsLockfiles {
			if isFile(filepath.Join(root, l[0])) {
				pm = l[1]
				break
			}
		}
		for _, name := range verifyTargets {
			ok, err := scriptsContain(scripts, name)
			if err != nil {
				return ProjectFacts{}, err
			}
			if ok {
				verify = append(verify, pm+" run "+name)
			}
		}
	}
	if isFile(filepath.Join(root, "pytest.ini")) || strings.Contains(readSmall(filepath.Join(root, "pyproject.toml")), "[tool.pytest") {
		verify = append(verify, "pytest")
	}
	if makefile := readSmall(filepath.Join(root, "Makefile")); makefile != "" {
		for _, name := range verifyTargets {
			if regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(name) + `[\s\v]*:`).MatchString(makefile) {
				verify = append(verify, "make "+name)
			}
		}
	}
	f := ProjectFacts{Manifests: []string{}, ContextFiles: []string{}}
	isContext := map[string]bool{}
	for _, c := range ContextFiles {
		isContext[c] = true
	}
	for _, m := range ProjectMarkers {
		if !isContext[m] && isFile(filepath.Join(root, m)) {
			f.Manifests = append(f.Manifests, m)
		}
	}
	pms := []string{}
	for _, l := range append(append([][2]string{}, pyLockfiles...), jsLockfiles...) {
		if isFile(filepath.Join(root, l[0])) {
			pms = append(pms, l[1])
		}
	}
	f.PackageManagers = dedupe(pms)
	f.VerifyCommands = dedupe(verify)
	if len(f.VerifyCommands) > maxVerifyCommands {
		f.VerifyCommands = f.VerifyCommands[:maxVerifyCommands]
	}
	for _, c := range ContextFiles {
		if isFile(filepath.Join(root, c)) {
			f.ContextFiles = append(f.ContextFiles, c)
		}
	}
	return f, nil
}

// ProjectFactsFor is official project_facts_for: nil outside a workspace.
func ProjectFactsFor(cwd string) (*FactsJSON, error) {
	_, root := WorkspaceRoots(cwd)
	if root == "" {
		return nil, nil
	}
	f, err := DetectProjectFacts(root)
	if err != nil {
		return nil, err
	}
	return &FactsJSON{Root: root, Manifests: f.Manifests, PackageManagers: f.PackageManagers, VerifyCommands: f.VerifyCommands, ContextFiles: f.ContextFiles}, nil
}
