package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official hermes_cli/relay_plugin_migrate.py + relay_plugin_cutover.py (v0.23.6).
func init() {
	Register("migrate relay", cmdMigrateRelay)
}

const (
	relayPluginsConfigEnv = "HERMES_NEMO_RELAY_PLUGINS_TOML"
	relayPluginsTOMLName  = "relay-plugins.toml"
)

var legacyRelayExportEnvVars = []string{
	"HERMES_NEMO_RELAY_ATOF_ENABLED", "HERMES_NEMO_RELAY_ATOF_OUTPUT_DIRECTORY", "HERMES_NEMO_RELAY_ATOF_FILENAME",
	"HERMES_NEMO_RELAY_ATOF_MODE", "HERMES_NEMO_RELAY_ATIF_ENABLED", "HERMES_NEMO_RELAY_ATIF_OUTPUT_DIRECTORY",
	"HERMES_NEMO_RELAY_ATIF_FILENAME_TEMPLATE", "HERMES_NEMO_RELAY_ATIF_AGENT_NAME", "HERMES_NEMO_RELAY_ATIF_AGENT_VERSION",
	"HERMES_NEMO_RELAY_ATIF_EXPORT_TIMEOUT_S", "HERMES_NEMO_RELAY_ATIF_MODEL_NAME", "HERMES_NEMO_RELAY_ATIF_SUBAGENT_EXPORT_MODE",
}

type relayMigrationResult struct {
	home            string
	tomlPath        string
	migratedVars    []string
	skippedReason   string
	validationError string
	diagnostics     int
}

func (r relayMigrationResult) migrated() bool { return r.tomlPath != "" && r.skippedReason == "" }

func relayTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func relayS(env map[string]string, name, def string) string {
	if v := strings.TrimSpace(env[name]); v != "" {
		return v
	}
	return def
}

// relayPluginPayload is relay_plugin_payload_from_legacy_env: the ComponentSpec.to_dict() document
// nemo_relay.observability (0.11) builds from the legacy variables.
func relayPluginPayload(env map[string]string) *pyval.Map {
	cfg := pyval.NewMap()
	cfg.Set("version", int64(4))
	if relayTruthy(env["HERMES_NEMO_RELAY_ATIF_ENABLED"]) {
		atif := pyval.NewMap()
		atif.Set("enabled", true)
		atif.Set("agent_name", relayS(env, "HERMES_NEMO_RELAY_ATIF_AGENT_NAME", "Hermes Agent"))
		if v := relayS(env, "HERMES_NEMO_RELAY_ATIF_AGENT_VERSION", ""); v != "" {
			atif.Set("agent_version", v)
		}
		atif.Set("model_name", relayS(env, "HERMES_NEMO_RELAY_ATIF_MODEL_NAME", "unknown"))
		if v := relayS(env, "HERMES_NEMO_RELAY_ATIF_OUTPUT_DIRECTORY", ""); v != "" {
			atif.Set("output_directory", v)
		}
		atif.Set("filename_template", relayS(env, "HERMES_NEMO_RELAY_ATIF_FILENAME_TEMPLATE", "hermes-atif-{session_id}.json"))
		atif.Set("include_observed_events", true)
		atif.Set("include_llm_requests", true)
		cfg.Set("atif", atif)
	}
	if relayTruthy(env["HERMES_NEMO_RELAY_ATOF_ENABLED"]) {
		mode := "append"
		if strings.ToLower(relayS(env, "HERMES_NEMO_RELAY_ATOF_MODE", "append")) == "overwrite" {
			mode = "overwrite"
		}
		sink := pyval.NewMap()
		sink.Set("type", "file")
		if v := relayS(env, "HERMES_NEMO_RELAY_ATOF_OUTPUT_DIRECTORY", ""); v != "" {
			sink.Set("output_directory", v)
		}
		sink.Set("filename", relayS(env, "HERMES_NEMO_RELAY_ATOF_FILENAME", "hermes-atof.jsonl"))
		sink.Set("mode", mode)
		atof := pyval.NewMap()
		atof.Set("enabled", true)
		atof.Set("sinks", []any{sink})
		cfg.Set("atof", atof)
	}
	otel := pyval.NewMap()
	otel.Set("enabled", false)
	otel.Set("endpoints", []any{})
	otel.Set("file_sinks", []any{})
	cfg.Set("opentelemetry", otel)
	policy := pyval.NewMap()
	policy.Set("unknown_component", "warn")
	policy.Set("unknown_field", "warn")
	policy.Set("unsupported_value", "error")
	cfg.Set("policy", policy)
	cfg.Set("enable_full_payloads", false)
	comp := pyval.NewMap()
	comp.Set("kind", "observability")
	comp.Set("enabled", true)
	comp.Set("config", cfg)
	doc := pyval.NewMap()
	doc.Set("version", int64(1))
	doc.Set("components", []any{comp})
	return doc
}

// validateRelayPayload is the subset of Relay's validate_exact that a payload built from the
// legacy variables can trip: the ATIF filename template (contains {session_id}, path-safe
// relative path in Rust Path::components terms). Error-level diagnostics → error (joined "; ").
func validateRelayPayload(doc *pyval.Map) error {
	comps, _ := doc.Get("components")
	var errs []string
	for _, c := range comps.([]any) {
		cfg, _ := c.(*pyval.Map).Get("config")
		atif, ok := cfg.(*pyval.Map).Get("atif")
		if !ok {
			continue
		}
		t, _ := atif.(*pyval.Map).Get("filename_template")
		tmpl, _ := t.(string)
		if !strings.Contains(tmpl, "{session_id}") {
			errs = append(errs, "ATIF filename_template must contain '{session_id}'")
		} else if !relayPathSafeRelative(tmpl) {
			errs = append(errs, "ATIF filename_template must be a path-safe relative path")
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

// relayPathSafeRelative: no root, no ".." component, no leading "." component (Rust keeps a
// leading CurDir and drops interior ones).
func relayPathSafeRelative(p string) bool {
	if strings.HasPrefix(p, "/") {
		return false
	}
	parts := strings.Split(p, "/")
	if parts[0] == "." {
		return false
	}
	for _, s := range parts {
		if s == ".." {
			return false
		}
	}
	return true
}

// --- tomli_w 1.x dumps (indent 4, no multiline strings) ---

func tomlBareKey(k string) bool {
	if k == "" {
		return false
	}
	for _, r := range k {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func tomlKey(k string) string {
	if tomlBareKey(k) {
		return k
	}
	return tomlString(k)
}

func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\b':
			b.WriteString(`\b`)
		case '\n':
			b.WriteString(`\n`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		default:
			if (r < 32 && r != '\t') || r == 127 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func tomlInlineTable(m *pyval.Map) string {
	if len(m.Keys) == 0 {
		return "{}"
	}
	parts := make([]string, 0, len(m.Keys))
	for _, k := range m.Keys {
		parts = append(parts, tomlKey(k)+" = "+tomlLiteral(m.M[k], 0))
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}

func tomlLiteral(v any, nest int) string {
	switch x := v.(type) {
	case bool:
		if x {
			return "true"
		}
		return "false"
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	case float64:
		return pyval.FloatRepr(x)
	case string:
		return tomlString(x)
	case []any:
		if len(x) == 0 {
			return "[]"
		}
		items := make([]string, len(x))
		for i, it := range x {
			items[i] = strings.Repeat("    ", nest+1) + tomlLiteral(it, nest+1)
		}
		return "[\n" + strings.Join(items, ",\n") + ",\n" + strings.Repeat("    ", nest) + "]"
	case *pyval.Map:
		return tomlInlineTable(x)
	}
	return tomlString(pyval.Str(v))
}

func tomlIsAOT(v any) bool {
	l, ok := v.([]any)
	if !ok || len(l) == 0 {
		return false
	}
	for _, it := range l {
		if _, ok := it.(*pyval.Map); !ok {
			return false
		}
	}
	return true
}

func tomlInlineSuitable(m *pyval.Map) bool {
	r := "    " + tomlInlineTable(m) + ","
	return utf8.RuneCountInString(r) <= 100 && !strings.Contains(r, "\n")
}

func tomlTableChunks(b *strings.Builder, t *pyval.Map, name string, insideAOT bool) {
	type tbl struct {
		key   string
		v     *pyval.Map
		inAOT bool
	}
	var literals []string
	var tables []tbl
	for _, k := range t.Keys {
		v := t.M[k]
		if m, ok := v.(*pyval.Map); ok {
			tables = append(tables, tbl{k, m, false})
			continue
		}
		if tomlIsAOT(v) {
			all := true
			for _, it := range v.([]any) {
				if !tomlInlineSuitable(it.(*pyval.Map)) {
					all = false
				}
			}
			if !all {
				for _, it := range v.([]any) {
					tables = append(tables, tbl{k, it.(*pyval.Map), true})
				}
				continue
			}
		}
		literals = append(literals, tomlKey(k)+" = "+tomlLiteral(v, 0)+"\n")
	}
	yielded := false
	if insideAOT || name != "" && (len(literals) > 0 || len(tables) == 0) {
		yielded = true
		if insideAOT {
			b.WriteString("[[" + name + "]]\n")
		} else {
			b.WriteString("[" + name + "]\n")
		}
	}
	if len(literals) > 0 {
		yielded = true
		for _, l := range literals {
			b.WriteString(l)
		}
	}
	for _, tb := range tables {
		if yielded {
			b.WriteString("\n")
		} else {
			yielded = true
		}
		dn := tomlKey(tb.key)
		if name != "" {
			dn = name + "." + dn
		}
		tomlTableChunks(b, tb.v, dn, tb.inAOT)
	}
}

func tomlDumps(doc *pyval.Map) string {
	var b strings.Builder
	tomlTableChunks(&b, doc, "", false)
	return b.String()
}

// --- migration ---

func readEnvLinesKeep(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := strings.ReplaceAll(strings.ReplaceAll(dotenv.DecodeBytes(raw), "\r\n", "\n"), "\r", "\n")
	var lines []string
	for len(text) > 0 {
		i := strings.IndexByte(text, '\n')
		if i < 0 {
			lines = append(lines, text)
			break
		}
		lines = append(lines, text[:i+1])
		text = text[i+1:]
	}
	return dotenv.SanitizeLines(lines), nil
}

func migrateProfileRelayEnv(h string, validate bool) relayMigrationResult {
	r := relayMigrationResult{home: h}
	envPath := filepath.Join(h, ".env")
	if st, err := os.Stat(envPath); err != nil || !st.Mode().IsRegular() {
		r.skippedReason = "no .env"
		return r
	}
	lines, err := readEnvLinesKeep(envPath)
	if err != nil {
		r.skippedReason = "no .env"
		return r
	}
	env := map[string]string{}
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") || !strings.Contains(s, "=") {
			continue
		}
		s = strings.TrimPrefix(s, "export ")
		k, v, _ := strings.Cut(s, "=")
		env[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `'"`)
	}
	var legacy []string
	for _, n := range legacyRelayExportEnvVars {
		if v, ok := env[n]; ok && strings.TrimSpace(v) != "" {
			legacy = append(legacy, n)
		}
	}
	sort.Strings(legacy)
	if len(legacy) == 0 {
		r.skippedReason = "no legacy exporter variables"
		return r
	}
	if strings.TrimSpace(env[relayPluginsConfigEnv]) != "" {
		r.skippedReason = relayPluginsConfigEnv + " already set"
		return r
	}
	if !relayTruthy(env["HERMES_NEMO_RELAY_ATIF_ENABLED"]) && !relayTruthy(env["HERMES_NEMO_RELAY_ATOF_ENABLED"]) {
		r.skippedReason = "no exporter enabled by the legacy variables"
		return r
	}
	payload := relayPluginPayload(env)
	if validate {
		if err := validateRelayPayload(payload); err != nil {
			r.validationError = "ValueError: " + err.Error()
			return r
		}
	}
	tomlPath := filepath.Join(h, relayPluginsTOMLName)
	header := "# NeMo Relay plugin configuration for Hermes (selected via " + relayPluginsConfigEnv + " in .env).\n" +
		"# Generated by `hermes update` from the legacy HERMES_NEMO_RELAY_ATIF_*/ATOF_* variables,\n" +
		"# which Relay no longer reads. Edit this file to change exporters.\n"
	if err := writeTextFile(tomlPath, header+tomlDumps(payload)); err != nil {
		r.validationError = "OSError: " + err.Error()
		return r
	}
	var out []string
	hasSelector := false
	for _, line := range lines {
		legacyLine := false
		for _, n := range legacyRelayExportEnvVars {
			if dotenv.LineDefinesKey(line, n) {
				legacyLine = true
				break
			}
		}
		if legacyLine {
			out = append(out, "# migrated to "+relayPluginsTOMLName+": "+strings.TrimRight(line, " \t\r\n\v\f")+"\n")
		} else {
			out = append(out, line)
		}
	}
	for _, line := range out {
		if dotenv.LineDefinesKey(line, relayPluginsConfigEnv) {
			hasSelector = true
		}
	}
	if !hasSelector {
		if n := len(out); n > 0 && !strings.HasSuffix(out[n-1], "\n") {
			out[n-1] += "\n"
		}
		out = append(out, relayPluginsConfigEnv+"="+dotenv.Quote(tomlPath)+"\n")
	}
	if err := dotenv.WriteLines(envPath, out, true); err != nil {
		r.validationError = "OSError: " + err.Error()
		return r
	}
	r.tomlPath = tomlPath
	r.migratedVars = legacy
	return r
}

// writeTextFile is Path.write_text: truncate-in-place, a new file gets 0666 &^ umask.
func writeTextFile(p, s string) error {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o666)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(f, s); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func printRelayMigrationReport(w io.Writer, results []relayMigrationResult) {
	var migrated, failed []relayMigrationResult
	for _, r := range results {
		if r.migrated() {
			migrated = append(migrated, r)
		}
		if r.validationError != "" {
			failed = append(failed, r)
		}
	}
	if len(migrated) == 0 && len(failed) == 0 {
		return
	}
	fmt.Fprintln(w)
	if len(migrated) > 0 {
		fmt.Fprintln(w, "\033[1;33m⚠  NeMo Relay exporter configuration migrated\033[0m")
		fmt.Fprintln(w, "   Relay no longer reads the legacy HERMES_NEMO_RELAY_ATIF_*/ATOF_* variables.")
		fmt.Fprintln(w, "   Each profile below now has a generated relay-plugins.toml selected by")
		fmt.Fprintf(w, "   %s in its .env (legacy lines commented out, not deleted):\n", relayPluginsConfigEnv)
		for _, r := range migrated {
			extra := ""
			if r.diagnostics > 0 {
				extra = fmt.Sprintf(" (%d Relay diagnostic(s))", r.diagnostics)
			}
			label := "default"
			if filepath.Base(filepath.Dir(r.home)) == "profiles" {
				label = filepath.Base(r.home)
			}
			fmt.Fprintf(w, "     • %s: %s%s\n", label, r.tomlPath, extra)
		}
		fmt.Fprintln(w, "   Restart the gateway to apply the migrated exporter settings. Review the file and adjust paths if needed.")
	}
	for _, r := range failed {
		fmt.Fprintf(w, "   ✗ %s: could not migrate Relay exporter vars — %s\n", r.home, r.validationError)
		fmt.Fprintf(w, "     Write %s by hand and set %s.\n", filepath.Join(r.home, relayPluginsTOMLName), relayPluginsConfigEnv)
	}
}

func migrateAllProfileRelayEnvs(validate bool) []relayMigrationResult {
	homes := append([]string{home.DefaultRoot()}, namedProfileDirs(false)...)
	out := make([]relayMigrationResult, 0, len(homes))
	for _, h := range homes {
		out = append(out, migrateProfileRelayEnv(h, validate))
	}
	return out
}

func cmdMigrateRelay(c *Ctx) int {
	noValidate, _ := c.Args["no_validate"].(bool)
	all, _ := c.Args["all_profiles"].(bool)
	var results []relayMigrationResult
	if all {
		results = migrateAllProfileRelayEnvs(!noValidate)
	} else {
		results = []relayMigrationResult{migrateProfileRelayEnv(home.Dir(), !noValidate)}
	}
	printRelayMigrationReport(c.Stdout, results)
	for _, r := range results {
		if !r.migrated() && r.validationError == "" {
			fmt.Fprintf(c.Stdout, "  %s: nothing to migrate (%s).\n", r.home, r.skippedReason)
		}
	}
	return 0
}
