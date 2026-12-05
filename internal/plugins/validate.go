package plugins

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Official config_schema types (plugins_manifest._CONFIG_SCHEMA_TYPES keys).
var configSchemaTypes = map[string]bool{
	"str": true, "string": true, "int": true, "integer": true,
	"float": true, "number": true, "bool": true, "boolean": true,
	"list": true, "array": true, "dict": true, "object": true, "secret": true,
}

var upperSnakeRE = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

var loadableEntrypoints = []string{"__init__.py", "desktop/plugin.js", "plugin.json"}

// ValidationCheck is one named admission check.
type ValidationCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// ValidationReport is official plugin_validate.ValidationReport (static subset).
type ValidationReport struct {
	Checks     []ValidationCheck `json:"checks"`
	Warnings   []string          `json:"warnings"`
	Isolation map[string]any `json:"isolation"`
}

// OK is true when every check passed.
func (r *ValidationReport) OK() bool {
	for _, c := range r.Checks {
		if !c.OK {
			return false
		}
	}
	return true
}

// ExitCode is 0 on pass, 1 on fail (official).
func (r *ValidationReport) ExitCode() int {
	if r.OK() {
		return 0
	}
	return 1
}

func (r *ValidationReport) add(name string, ok bool, detail string) {
	r.Checks = append(r.Checks, ValidationCheck{Name: name, OK: ok, Detail: detail})
}

func (r *ValidationReport) warn(msg string) {
	r.Warnings = append(r.Warnings, msg)
}

// ToDict is official ValidationReport.to_dict.
func (r *ValidationReport) ToDict() map[string]any {
	checks := make([]map[string]any, 0, len(r.Checks))
	for _, c := range r.Checks {
		checks = append(checks, map[string]any{
			"name": c.Name, "ok": c.OK, "detail": c.Detail,
		})
	}
	out := map[string]any{
		"ok":       r.OK(),
		"checks":   checks,
		"warnings": append([]string{}, r.Warnings...),
		"isolation": r.Isolation,
	}
	return out
}

// ValidatePluginDir is a static-only subset of official validate_plugin_dir:
// reads fixture plugin path (manifest + source audit), never imports plugin
// code, never installs deps, never writes. Capability probe / oauth deep
// admission leftover; security scan, python-deps, language packs, desktop,
// core-override, and declared built-in tool collisions static-checked.
func ValidatePluginDir(pluginDir string) *ValidationReport {
	report := &ValidationReport{}
	pluginDir = filepath.Clean(strings.TrimSpace(pluginDir))
	if pluginDir == "" || pluginDir == "." {
		report.add("plugin directory", false, "path is required")
		return report
	}

	st, err := os.Lstat(pluginDir)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		report.add("plugin directory", false, fmt.Sprintf("%s is not a directory", pluginDir))
		return report
	}

	manifestFile := nativeManifestFile(pluginDir)
	if manifestFile == "" {
		portable := filepath.Join(pluginDir, "plugin.json")
		if pst, err := os.Lstat(portable); err == nil && pst.Mode().IsRegular() {
			return validatePortableStatic(report, pluginDir)
		}
		report.add("manifest", false, "no plugin.yaml (or portable plugin.json) in the plugin directory")
		return report
	}

	data, err := os.ReadFile(manifestFile)
	if err != nil {
		report.add("manifest", false, fmt.Sprintf("plugin.yaml failed to parse: %v", err))
		return report
	}
	var raw any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		report.add("manifest", false, fmt.Sprintf("plugin.yaml failed to parse: %v", err))
		return report
	}
	manifest := asStringKeyedMap(raw)
	if manifest == nil {
		report.add("manifest", false, "plugin.yaml must be a mapping")
		return report
	}
	report.add("manifest", true, "plugin.yaml parses")

	checkManifestFields(report, manifest)
	checkRequiresHermes(report, manifest)
	checkConfigSpec(report, manifest)
	checkRequiresEnv(report, manifest)
	checkOAuthStatic(report, manifest)
	checkLoadable(report, pluginDir, manifest)
	checkPythonDependencies(report, pluginDir, manifest)

	report.warn("capability probe skipped (static validate; plugin code is not imported)")
	checkBuiltinCollisions(report, manifest)
	checkPrivateImports(report, pluginDir)
	checkSecurityScan(report, pluginDir)
	checkLanguagePacks(report, pluginDir, manifest)
	checkDesktopSurface(report, pluginDir)
	checkCoreOverride(report, pluginDir)

	iso := AuditPluginDir(pluginDir)
	report.Isolation = map[string]any{
		"verdict":     iso.Verdict,
		"host_ready":  iso.HostReady(),
		"reasons":     append([]string{}, iso.Reasons...),
		"notes":       []string{},
		"ctx_methods": []string{},
	}
	return report
}

func validatePortableStatic(report *ValidationReport, pluginDir string) *ValidationReport {
	// Portable plugin.json: name + hermes config_schema + MCP trust/costs/availability
	// (incl. version-inspect detail) + skills diagnostics + stdio shape/SSE reject +
	// scoped ./ path expand (read-only; no data-dir mkdir) + security/desktop.
	// Location-kind resolve I/O leftover; portable manifest field/name gates: P12z.
	m, ok := loadJSONManifest(filepath.Join(pluginDir, "plugin.json"))
	if !ok || m == nil {
		report.add("portable manifest", false, "plugin.json failed validation: unreadable")
		return report
	}
	mDiags, mFatal := portableManifestDiagnostics(m)
	for _, d := range mDiags {
		report.warn(d)
	}
	if mFatal != "" {
		report.add("portable manifest", false, "plugin.json failed validation: "+mFatal)
		return report
	}
	var mcpServers map[string]any
	var mcpNames map[string]bool
	if portableHasMCPSurface(m, pluginDir) {
		var err error
		mcpServers, mcpNames, err = preparePortableMCP(report, pluginDir, m)
		if err != nil {
			report.add("portable manifest", false, "plugin.json failed validation: "+err.Error())
			return report
		}
	}
	report.add("portable manifest", true, "plugin.json parses (Agent Plugins v1)")
	name := strings.TrimSpace(asString(m["name"]))
	if name != "" {
		report.add("manifest fields", true, "name present")
	} else {
		report.add("manifest fields", false, "plugin.json missing required 'name'")
	}
	checkConfigSpec(report, map[string]any{"config_schema": portableHermesConfigSchema(m)})
	if mcpServers != nil {
		reportPortableMCP(report, mcpServers, mcpNames)
	}
	for _, d := range discoverPortableSkillDiagnostics(pluginDir) {
		report.warn(d)
	}
	checkSecurityScan(report, pluginDir)
	checkDesktopSurface(report, pluginDir)
	iso := AuditPluginDir(pluginDir)
	report.Isolation = map[string]any{
		"verdict": iso.Verdict, "host_ready": iso.HostReady(),
		"reasons": append([]string{}, iso.Reasons...), "notes": []string{}, "ctx_methods": []string{},
	}
	report.warn("capability probe skipped (portable package; no register())")
	return report
}

func checkManifestFields(report *ValidationReport, manifest map[string]any) {
	var missing []string
	for _, f := range []string{"name", "version", "description"} {
		if !truthyManifestField(manifest[f]) {
			missing = append(missing, f)
		}
	}
	if len(missing) > 0 {
		report.add("manifest fields", false, "plugin.yaml missing required field(s): "+strings.Join(missing, ", "))
		return
	}
	report.add("manifest fields", true, "name, version, description present")
}

func truthyManifestField(v any) bool {
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case string:
		return x != ""
	case bool:
		return x
	case int:
		return x != 0
	case float64:
		return x != 0
	default:
		return true
	}
}

func checkRequiresHermes(report *ValidationReport, manifest map[string]any) {
	spec := strings.TrimSpace(asString(manifest["requires_hermes"]))
	if spec == "" {
		report.add("requires_hermes", true, "not declared")
		return
	}
	if requiresHermesSpecValid(spec) {
		report.add("requires_hermes", true, fmt.Sprintf("spec %q parses", spec))
		return
	}
	report.add("requires_hermes", false,
		fmt.Sprintf("requires_hermes spec %q does not parse (expected e.g. \">=0.19\" or \">=0.19, <1.0\")", spec))
}

// requiresHermesSpecValid is official _requires_hermes_spec_valid (stricter than load-time).
func requiresHermesSpecValid(spec string) bool {
	for _, clause := range strings.Split(spec, ",") {
		clause = strings.TrimSpace(clause)
		if clause == "" {
			continue
		}
		target := clause
		if m := versionComparatorRE.FindStringSubmatch(clause); m != nil {
			target = m[2]
		}
		if _, ok := versionTuple(target); !ok {
			return false
		}
	}
	return true
}

func checkConfigSpec(report *ValidationReport, manifest map[string]any) {
	raw := manifest["config_schema"]
	if raw == nil {
		report.add("config schema", true, "not declared")
		return
	}
	switch x := raw.(type) {
	case map[string]any:
		if len(x) == 0 {
			report.add("config schema", true, "not declared")
			return
		}
	case []any:
		if len(x) == 0 {
			report.add("config schema", true, "not declared")
			return
		}
	}
	var problems []string
	m, ok := raw.(map[string]any)
	if !ok {
		// yaml may give map[any]any already converted by asStringKeyedMap
		problems = append(problems, "config_schema: must be a mapping of key -> spec")
		report.add("config schema", false, strings.Join(problems, "; "))
		return
	}
	for skey, spec := range m {
		sm, ok := spec.(map[string]any)
		if !ok {
			problems = append(problems, fmt.Sprintf("config_schema.%s: must be a mapping (e.g. {type: str})", skey))
			continue
		}
		if typ, exists := sm["type"]; exists && typ != nil {
			t := strings.ToLower(strings.TrimSpace(asString(typ)))
			if t != "" && !configSchemaTypes[t] {
				keys := sortedConfigTypes()
				problems = append(problems, fmt.Sprintf("config_schema.%s: type must be one of %s", skey, strings.Join(keys, "/")))
			}
		}
		if req, exists := sm["required"]; exists && req != nil {
			if _, isBool := req.(bool); !isBool {
				problems = append(problems, fmt.Sprintf("config_schema.%s: required must be a boolean", skey))
			}
		}
	}
	if len(problems) > 0 {
		report.add("config schema", false, strings.Join(problems, "; "))
		return
	}
	report.add("config schema", true, "shape valid")
}

func sortedConfigTypes() []string {
	out := make([]string, 0, len(configSchemaTypes))
	for k := range configSchemaTypes {
		out = append(out, k)
	}
	// stable-ish alphabetical
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func checkRequiresEnv(report *ValidationReport, manifest map[string]any) {
	raw := manifest["requires_env"]
	var problems []string
	var list []any
	switch x := raw.(type) {
	case nil:
		list = nil
	case []any:
		list = x
	default:
		problems = append(problems, "requires_env: must be a list")
		list = nil
	}
	for i, entry := range list {
		var name string
		switch e := entry.(type) {
		case string:
			name = e
		case map[string]any:
			name = asString(e["name"])
		default:
			problems = append(problems, fmt.Sprintf("requires_env[%d]: must be a string or mapping", i))
			continue
		}
		if !upperSnakeRE.MatchString(name) {
			problems = append(problems, fmt.Sprintf("requires_env[%d]: %q is not UPPER_SNAKE_CASE", i, name))
		}
	}
	if len(problems) > 0 {
		report.add("requires_env", false, strings.Join(problems, "; "))
		return
	}
	report.add("requires_env", true, "all entries UPPER_SNAKE")
}

func checkOAuthStatic(report *ValidationReport, manifest map[string]any) {
	raw := manifest["oauth"]
	if raw == nil {
		report.add("oauth", true, "not declared")
		return
	}
	if list, ok := raw.([]any); ok && len(list) == 0 {
		report.add("oauth", true, "not declared")
		return
	}
	// Deep oauth admission (https / IdP domains / token URL) leftover — fail closed.
	report.add("oauth", false, "oauth clients declared; deep oauth admission leftover in static validate")
}

func checkLoadable(report *ValidationReport, pluginDir string, manifest map[string]any) {
	var present []string
	for _, rel := range loadableEntrypoints {
		p := filepath.Join(pluginDir, filepath.FromSlash(rel))
		if !underDir(pluginDir, p) {
			continue
		}
		st, err := os.Lstat(p)
		if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			continue
		}
		present = append(present, rel)
	}
	if truthyManifestField(manifest["provides_locales"]) {
		loc := filepath.Join(pluginDir, "locales")
		if st, err := os.Lstat(loc); err == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
			present = append(present, "locales/ (language pack)")
		}
	}
	if len(present) > 0 {
		report.add("loadable", true, "entry: "+strings.Join(present, ", "))
		return
	}
	report.add("loadable", false,
		"nothing to load: no __init__.py, desktop/plugin.js, plugin.json or provides_locales + locales/ beside "+
			"plugin.yaml (pip-layout packages need a directory-plugin wrapper with a pyproject.toml declaring the deps)")
}

// FormatValidate is official cmd_validate text typography with Rich markup stripped.
func FormatValidate(report *ValidationReport) string {
	var b strings.Builder
	b.WriteByte('\n')
	for _, c := range report.Checks {
		mark := "✗"
		if c.OK {
			mark = "✓"
		}
		line := mark + " " + c.Name
		if c.Detail != "" {
			line += " — " + c.Detail
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	for _, w := range report.Warnings {
		b.WriteString("⚠ " + w)
		b.WriteByte('\n')
	}
	if report.Isolation != nil {
		iso := IsolationReport{
			Verdict: asString(report.Isolation["verdict"]),
		}
		if rs, ok := report.Isolation["reasons"].([]string); ok {
			iso.Reasons = rs
		} else if ra, ok := report.Isolation["reasons"].([]any); ok {
			for _, x := range ra {
				iso.Reasons = append(iso.Reasons, asString(x))
			}
		}
		mark := "◇"
		if iso.HostReady() {
			mark = "◆"
		}
		fmt.Fprintf(&b, "%s Isolation — %s\n", mark, iso.Summary())
	}
	b.WriteByte('\n')
	if report.OK() {
		b.WriteString("Validation passed.\n")
	} else {
		b.WriteString("Validation failed.\n")
	}
	return b.String()
}

// FormatValidateJSON is official --json envelope.
func FormatValidateJSON(report *ValidationReport) string {
	b, err := json.MarshalIndent(report.ToDict(), "", "  ")
	if err != nil {
		return "{}\n"
	}
	return string(b) + "\n"
}
