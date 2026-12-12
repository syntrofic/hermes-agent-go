// Package verify implements the runtime recipe detector, smoke test runner
// and optional verification evidence ledger for hermes verify (v0.23.6).
package verify

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/codingctx"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

type Recipe struct {
	Name      string   `json:"name"`
	Kind      string   `json:"kind"`
	Bootstrap []string `json:"bootstrap"`
	Build     []string `json:"build"`
	Test      []string `json:"test"`
	Start     *string  `json:"start"`
	Port      *int     `json:"port"`
	Readiness string   `json:"readinessPath"`
	Evidence  []string `json:"evidence"`
}

func recipe(name, kind string, evidence ...string) *Recipe {
	if evidence == nil {
		evidence = []string{}
	}
	return &Recipe{Name: name, Kind: kind, Bootstrap: []string{}, Build: []string{}, Test: []string{}, Readiness: "/", Evidence: evidence}
}
func ptr[T any](v T) *T { return &v }
func text(v any) string { s, _ := v.(string); return strings.TrimSpace(s) }
func list(v any) []string {
	items, ok := v.([]any)
	if !ok {
		items = []any{v}
	}
	out := []string{}
	for _, value := range items {
		if s := text(value); s != "" {
			out = append(out, s)
		}
	}
	return out
}
func DecodeRecipe(raw map[string]any) *Recipe {
	field := func(key, alias string) any {
		value := raw[key]
		switch v := value.(type) {
		case nil:
			return raw[alias]
		case string:
			if v == "" {
				return raw[alias]
			}
		case []any:
			if len(v) == 0 {
				return raw[alias]
			}
		case float64:
			if v == 0 {
				return raw[alias]
			}
		}
		return value
	}
	name := text(field("name", "appLabel"))
	if name == "" {
		return nil
	}
	kind := text(field("kind", "appKind"))
	if kind == "" {
		kind = "unknown"
	}
	r := recipe(name, kind)
	r.Bootstrap = list(field("bootstrap", "installCommands"))
	r.Build = list(field("build", "buildCommands"))
	r.Test = list(field("test", "testCommands"))
	r.Evidence = list(raw["evidence"])
	if start := text(field("start", "startCommand")); start != "" {
		r.Start = &start
	}
	if n, err := strconv.Atoi(strings.TrimSpace(fmt.Sprint(field("port", "startPort")))); err == nil && n > 0 && n < 65536 {
		r.Port = &n
	}
	if ready, ok := field("readinessPath", "readiness_path").(string); ok && strings.HasPrefix(ready, "/") {
		r.Readiness = ready
	}
	return r
}

func ManifestPath(root string) string { return filepath.Join(root, ".hermes", "environment.json") }

// Detector reads are bounded and never execute discovery commands.
func read(root, name string) (string, bool) {
	const limit = 8 << 20
	path := filepath.Join(root, name)
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > limit {
		return "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(b) > limit || !utf8.Valid(b) {
		return "", false
	}
	return strings.TrimPrefix(string(b), "\ufeff"), true
}

func LoadOrDetect(root string) (*Recipe, string) {
	if body, ok := read(root, ".hermes/environment.json"); ok {
		var raw map[string]any
		if json.Unmarshal([]byte(body), &raw) == nil {
			if nested, exists := raw["recipe"]; exists {
				raw, _ = nested.(map[string]any)
			}
			if r := DecodeRecipe(raw); r != nil {
				return r, "manifest"
			}
		}
	}
	return Detect(root), "detected"
}

func Save(root string, r *Recipe) (string, error) {
	path := ManifestPath(root)
	payload := struct {
		Version   int     `json:"version"`
		Recipe    *Recipe `json:"recipe"`
		UpdatedAt string  `json:"updatedAt"`
	}{1, r, time.Now().UTC().Format("2006-01-02T15:04:05.000000+00:00")}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	if err = dir.Mkdir(".hermes", 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	if st, e := dir.Lstat(".hermes"); e != nil || !st.IsDir() {
		return "", fmt.Errorf("unsafe manifest directory %s", filepath.Dir(path))
	}
	child, err := dir.OpenRoot(".hermes")
	if err != nil {
		return "", err
	}
	defer child.Close()
	temp := "environment.json." + strconv.FormatInt(time.Now().UnixNano(), 10)
	f, err := child.OpenFile(temp, os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	defer child.Remove(temp)
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err = enc.Encode(payload)
	closeErr := f.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	if err = child.Rename(temp, "environment.json"); err != nil {
		return "", err
	}
	return path, nil
}

// MergeFacts only supplements freshly detected recipes. A saved manifest is
// authoritative even if it explicitly clears phases.
func (r *Recipe) MergeFacts(root string) {
	facts, err := codingctx.DetectProjectFacts(root)
	if err != nil {
		return
	}
	seen := map[string]bool{}
	for _, commands := range [][]string{r.Bootstrap, r.Build, r.Test} {
		for _, command := range commands {
			seen[strings.TrimSpace(command)] = true
		}
	}
	for _, command := range facts.VerifyCommands {
		c := strings.TrimSpace(command)
		if c != "" && !seen[c] {
			r.Test = append(r.Test, c)
			seen[c] = true
		}
	}
}

func first(root string, names ...string) string {
	for _, n := range names {
		if _, err := os.Stat(filepath.Join(root, n)); err == nil {
			return n
		}
	}
	return ""
}

func manager(root string) string {
	for _, row := range [][2]string{{"pnpm-lock.yaml", "pnpm"}, {"bun.lock", "bun"}, {"bun.lockb", "bun"}, {"yarn.lock", "yarn"}, {"package-lock.json", "npm"}, {"uv.lock", "uv"}, {"poetry.lock", "poetry"}, {"Pipfile.lock", "pipenv"}} {
		if first(root, row[0]) != "" {
			return row[1]
		}
	}
	return ""
}

var portFlag = regexp.MustCompile(`(?:--port|-p)\s+(\d{2,5})`)
var portEnv = regexp.MustCompile(`\bPORT=(\d{2,5})\b`)
var makeTarget = regexp.MustCompile(`^([A-Za-z0-9_.-]+):(?:\s|$)`)

func nodeRecipe(root string, pkg *pyval.Map) *Recipe {
	deps := map[string]bool{}
	for _, section := range []string{"dependencies", "devDependencies"} {
		if obj, ok := pkg.M[section].(*pyval.Map); ok {
			for k := range obj.M {
				deps[k] = true
			}
		}
	}
	scripts, ok := pkg.M["scripts"].(*pyval.Map)
	if !ok {
		scripts = pyval.NewMap()
	}
	r := recipe("Node.js app", "node", "Detected package.json")
	defaultPort := 0
	for _, fw := range []struct {
		dep, kind, label string
		port             int
	}{
		{"next", "nextjs", "Next.js", 3000}, {"@sveltejs/kit", "sveltekit", "SvelteKit", 5173}, {"astro", "astro", "Astro", 4321},
		{"@remix-run/dev", "remix", "Remix", 3000}, {"@remix-run/react", "remix", "Remix", 3000},
		{"react-scripts", "cra", "Create React App", 3000}, {"vite", "vite", "Vite", 5173},
	} {
		if deps[fw.dep] {
			r.Kind, r.Name, defaultPort = fw.kind, fw.label, fw.port
			break
		}
	}
	pm := manager(root)
	if pm != "" {
		r.Evidence = append(r.Evidence, "Package manager: "+pm)
	}
	names := strings.Join(scripts.Keys, ", ")
	if names == "" {
		names = "(none)"
	}
	r.Evidence = append(r.Evidence, "Scripts: "+names)
	prefix, install := "npm run ", "npm install"
	switch pm {
	case "pnpm", "yarn":
		prefix = pm + " "
		install = pm + " install"
	case "bun":
		prefix = "bun run "
		install = "bun install"
	}
	r.Bootstrap = []string{install}
	for _, target := range []string{"dev", "start"} {
		script := text(scripts.M[target])
		if script == "" {
			continue
		}
		r.Start = ptr(prefix + target)
		for _, re := range []*regexp.Regexp{portFlag, portEnv} {
			if m := re.FindStringSubmatch(script); m != nil {
				if n, _ := strconv.Atoi(m[1]); n != 0 {
					defaultPort = n
				}
				break
			}
		}
		if defaultPort != 0 {
			r.Port = &defaultPort
		}
		break
	}
	for _, n := range []string{"build", "typecheck"} {
		if text(scripts.M[n]) != "" {
			r.Build = append(r.Build, prefix+n)
		}
	}
	for _, n := range []string{"test", "check", "lint"} {
		if text(scripts.M[n]) != "" {
			r.Test = append(r.Test, prefix+n)
		}
	}
	return r
}

func pythonRecipe(root string) *Recipe {
	py, _ := read(root, "pyproject.toml")
	req, _ := read(root, "requirements.txt")
	manage := first(root, "manage.py") != ""
	if py == "" && req == "" && !manage && first(root, "setup.py") == "" {
		return nil
	}
	lower := strings.ToLower(py + "\n" + req)
	install := map[string]string{"uv": "uv sync", "poetry": "poetry install", "pipenv": "pipenv install"}[manager(root)]
	if install == "" {
		install = "pip install -r requirements.txt"
		if py != "" && req == "" {
			install = "pip install -e ."
		}
	}
	r := recipe("Python project", "python", "Detected Python project")
	r.Bootstrap = []string{install}
	if first(root, "tests") != "" {
		r.Test = []string{"pytest"}
	}
	switch {
	case manage || strings.Contains(lower, "django"):
		r.Kind, r.Name = "django", "Django app"
		r.Test = []string{"python manage.py test"}
		r.Start = ptr("python manage.py runserver 0.0.0.0:8000")
		r.Port = ptr(8000)
		r.Evidence = []string{"Detected Django dependency"}
		if manage {
			r.Evidence[0] = "Detected manage.py"
		}
		if py != "" {
			r.Evidence = append(r.Evidence, "Detected pyproject.toml")
		}
	case strings.Contains(lower, "fastapi") || strings.Contains(lower, "uvicorn"):
		r.Kind, r.Name = "fastapi", "FastAPI app"
		module := first(root, "main.py", "app.py")
		if module == "" {
			module = "main.py"
		}
		r.Start = ptr("uvicorn " + strings.TrimSuffix(module, ".py") + ":app --host 0.0.0.0 --port 8000")
		r.Port = ptr(8000)
		r.Evidence = append(r.Evidence, "Detected FastAPI/Uvicorn dependency")
	case strings.Contains(lower, "flask"):
		r.Kind, r.Name = "flask", "Flask app"
		module := first(root, "app.py", "main.py")
		if module == "" {
			module = "app.py"
		}
		r.Start = ptr("flask --app " + module + " run --host 0.0.0.0 --port 5000")
		r.Port = ptr(5000)
		r.Evidence = append(r.Evidence, "Detected Flask dependency")
	default:
		if len(r.Test) == 0 {
			r.Test = []string{"python -m unittest discover"}
		}
	}
	return r
}

func makeRecipe(body string) *Recipe {
	targets := map[string]bool{}
	names := []string{}
	for line := range strings.SplitSeq(body, "\n") {
		if m := makeTarget.FindStringSubmatch(line); m != nil {
			names = append(names, m[1])
			targets[m[1]] = true
		}
	}
	if len(names) == 0 {
		names = []string{"(none)"}
	}
	pick := func(keys ...string) []string {
		for _, k := range keys {
			if targets[k] {
				return []string{"make " + k}
			}
		}
		return []string{}
	}
	r := recipe("Makefile-driven project", "make", "Detected Makefile", "Targets: "+strings.Join(names, ", "))
	r.Bootstrap = pick("install", "setup", "bootstrap")
	r.Build = pick("build", "compile")
	r.Test = pick("test", "check")
	if start := pick("run", "start", "serve", "dev"); len(start) > 0 {
		r.Start = &start[0]
	}
	return r
}

func Detect(root string) *Recipe {
	if s, ok := read(root, "package.json"); ok && json.Valid([]byte(s)) {
		value, _ := pyval.FromJSON([]byte(s))
		if pkg, ok := value.(*pyval.Map); ok {
			return nodeRecipe(root, pkg)
		}
	}
	if r := pythonRecipe(root); r != nil {
		return r
	}
	for _, tc := range []struct{ file, name, kind, build, test, start, entry string }{
		{"go.mod", "Go project", "go", "go build ./...", "go test ./...", "go run .", "main.go"},
		{"Cargo.toml", "Rust project", "rust", "cargo build", "cargo test", "cargo run", "src/main.rs"},
		{"pom.xml", "Maven project", "maven", "mvn package", "mvn test", "", ""},
	} {
		if first(root, tc.file) == "" {
			continue
		}
		r := recipe(tc.name, tc.kind, "Detected "+tc.file)
		r.Build = []string{tc.build}
		r.Test = []string{tc.test}
		if tc.entry != "" && first(root, tc.entry) != "" {
			r.Start = ptr(tc.start)
		}
		return r
	}
	if first(root, "build.gradle", "build.gradle.kts") != "" {
		gradle := "gradle"
		if first(root, "gradlew") != "" {
			gradle = "./gradlew"
		}
		r := recipe("Gradle project", "gradle", "Detected Gradle build file")
		r.Build = []string{gradle + " build"}
		r.Test = []string{gradle + " test"}
		return r
	}
	if s, ok := read(root, "Makefile"); ok {
		return makeRecipe(s)
	}
	if file := first(root, "docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml"); file != "" {
		r := recipe("docker-compose project", "compose", "Detected "+file)
		r.Build = []string{"docker compose build"}
		r.Start = ptr("docker compose up")
		return r
	}
	return nil
}
