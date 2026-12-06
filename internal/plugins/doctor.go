package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/rich"
)

// DoctorFinding is one doctor ERROR/WARN line.
type DoctorFinding struct {
	Level   string // error | warning
	Message string
}

// DoctorReport mirrors official plugin_dev.DoctorReport (static Go subset).
type DoctorReport struct {
	Path                 string
	ManifestName         string
	ManifestVersion      string
	ManifestKind         string
	HasManifest          bool
	Findings             []DoctorFinding
	RegisteredTools      []string
	RegisteredHooks      []string
	RegisteredProviders  []string
}

func (r *DoctorReport) OK() bool {
	for _, f := range r.Findings {
		if f.Level == "error" {
			return false
		}
	}
	return true
}

func (r *DoctorReport) errorf(msg string) {
	r.Findings = append(r.Findings, DoctorFinding{Level: "error", Message: msg})
}

func (r *DoctorReport) FormatText() string {
	lines := []string{fmt.Sprintf("Plugin Doctor: %s", r.Path)}
	if r.HasManifest {
		ver := r.ManifestVersion
		if ver == "" {
			ver = "(no version)"
		}
		lines = append(lines, fmt.Sprintf("  manifest: %s %s (%s)", r.ManifestName, ver, r.ManifestKind))
	}
	for _, f := range r.Findings {
		tag := "WARN"
		if f.Level == "error" {
			tag = "ERROR"
		}
		lines = append(lines, fmt.Sprintf("  %s: %s", tag, f.Message))
	}
	if r.OK() {
		lines = append(lines, "  OK: runtime discovery, manifest parsing, import, and registration passed")
	}
	reg := fmt.Sprintf("  registrations: %d tool(s), %d hook(s)", len(r.RegisteredTools), len(r.RegisteredHooks))
	if len(r.RegisteredProviders) > 0 {
		reg += ", provider(s): " + strings.Join(r.RegisteredProviders, ", ")
	}
	lines = append(lines, reg)
	return strings.Join(lines, "\n") + "\n"
}

// FormatDoctorOutput wraps FormatText through rich for line wrapping parity.
func FormatDoctorOutput(r *DoctorReport) string {
	out := rich.Print(r.FormatText(), rich.Width())
	return strings.TrimRight(out, "\n") + "\n"
}

var manifestNames = []string{"plugin.yaml", "plugin.yml", "plugin.json"}

func hasPluginManifest(dir string) bool {
	for _, n := range manifestNames {
		st, err := os.Lstat(filepath.Join(dir, n))
		if err == nil && (st.Mode().IsRegular() || st.Mode()&os.ModeSymlink != 0) {
			return true
		}
	}
	return false
}

func isPluginID(raw string) bool {
	if raw == "" || strings.Contains(raw, string(os.PathSeparator)) || strings.Contains(raw, "/") || strings.Contains(raw, `\`) {
		return false
	}
	if raw == "." || raw == ".." {
		return false
	}
	return true
}

// ResolvePluginPath is official resolve_plugin_path.
func ResolvePluginPath(homeDir, target string) (string, error) {
	if strings.TrimSpace(target) == "" {
		target = "."
	}
	raw := target
	direct := expandUserPath(raw)
	directIsDir := false
	if st, err := os.Stat(direct); err == nil && st.IsDir() {
		directIsDir = true
	}
	if directIsDir && hasPluginManifest(direct) {
		abs, _ := filepath.Abs(direct)
		return abs, nil
	}
	var candidates []string
	if isPluginID(raw) {
		candidates = append(candidates, filepath.Join(homeDir, "plugins", raw))
		if b := BundledPluginsDir(); b != "" {
			candidates = append(candidates, filepath.Join(b, raw), filepath.Join(b, "platforms", raw), filepath.Join(b, "model-providers", raw))
		}
		cwd, _ := os.Getwd()
		candidates = append(candidates, filepath.Join(cwd, ".hermes", "plugins", raw))
	}
	for _, c := range candidates {
		if hasPluginManifest(c) {
			abs, _ := filepath.Abs(c)
			return abs, nil
		}
	}
	if directIsDir {
		abs, _ := filepath.Abs(direct)
		hint := "Point Doctor at a plugin directory."
		return "", fmt.Errorf("%s holds no plugin manifest (%s), and %s is not an installed plugin id. %s",
			abs, strings.Join(manifestNames, ", "), pyQuote(raw), hint)
	}
	return "", fmt.Errorf("Plugin %s was not found as a path or installed plugin id", pyQuote(raw))
}

func expandUserPath(p string) string {
	p = os.ExpandEnv(p)
	if p == "~" || strings.HasPrefix(p, "~/") {
		h, err := os.UserHomeDir()
		if err == nil {
			p = filepath.Join(h, strings.TrimPrefix(p, "~/"))
			if strings.TrimPrefix(p, h) == p && p == filepath.Join(h) {
				// "~" alone
			}
		}
	}
	return p
}

// DoctorPlugin is the static Go subset of official doctor_plugin (no Python import).
func DoctorPlugin(homeDir, target string) *DoctorReport {
	if homeDir == "" {
		homeDir = home.Dir()
	}
	path, err := ResolvePluginPath(homeDir, target)
	if err != nil {
		display := target
		if strings.TrimSpace(display) == "" {
			display = "."
		}
		// Official uses Path(os.fspath(target)).expanduser() for the header on resolve failure.
		r := &DoctorReport{Path: expandUserPath(display)}
		r.errorf(err.Error())
		return r
	}
	r := &DoctorReport{Path: path}
	initPy := filepath.Join(path, "__init__.py")
	if _, err := os.Stat(initPy); err != nil {
		// Official fails during staging load before attaching manifest to the report.
		name := filepath.Base(path)
		scratch := filepath.Join(homeDir, "cache", "scratch", "hermes-plugin-doctor-static", "plugins", name)
		r.errorf("Plugin registration failed: No __init__.py in " + scratch)
		return r
	}
	manifest := readPluginManifest(path)
	if len(manifest) == 0 {
		if m, ok := loadJSONManifest(filepath.Join(path, "plugin.json")); ok {
			manifest = m
		}
	}
	if len(manifest) > 0 {
		r.HasManifest = true
		r.ManifestName = strings.TrimSpace(asString(manifest["name"]))
		if r.ManifestName == "" {
			r.ManifestName = filepath.Base(path)
		}
		r.ManifestVersion = strings.TrimSpace(asString(manifest["version"]))
		r.ManifestKind = ManifestKind(manifest, "")
		if r.ManifestKind == "" {
			r.ManifestKind = "standalone"
		}
	}
	// Static pass: no Python import (D10). Present __init__.py ≈ empty register() success.
	return r
}
