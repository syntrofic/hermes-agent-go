package plugins

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Isolation modes (official plugins.isolation).
const (
	IsolationInProcess = "in_process"
	IsolationHost      = "host"
)

// Verdicts from the static audit (never imports plugin code).
const (
	VerdictPortable  = "portable"
	VerdictHost      = "host"
	VerdictInProcess = "in_process"
)

// IsolationReport mirrors official IsolationReport for show Runs-in.
type IsolationReport struct {
	Verdict string
	Reasons []string
}

// HostReady is true when the plugin may load under plugins.isolation: host.
func (r IsolationReport) HostReady() bool {
	return r.Verdict == VerdictHost || r.Verdict == VerdictPortable
}

// Summary is official IsolationReport.summary().
func (r IsolationReport) Summary() string {
	switch r.Verdict {
	case VerdictPortable:
		return "portable plugin (no Python): runs anywhere"
	case VerdictHost:
		return "runs in the plugin host (plugins.isolation: host)"
	default:
		if len(r.Reasons) == 0 {
			return "in-process only"
		}
		return "in-process only: " + strings.Join(r.Reasons, "; ")
	}
}

// IsolationMode reads plugins.isolation (default in_process). HERMES_PLUGIN_HOST_PROCESS=1
// forces in_process (official host-child guard).
func IsolationMode(cfg *pyval.Map) string {
	if os.Getenv("HERMES_PLUGIN_HOST_PROCESS") == "1" {
		return IsolationInProcess
	}
	raw := ""
	if cfg != nil {
		if sec, ok := cfg.M["plugins"].(*pyval.Map); ok {
			if v, ok := sec.Get("isolation"); ok {
				raw, _ = v.(string)
			}
		}
	}
	mode := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(raw)), "-", "_")
	if mode == "" {
		return IsolationInProcess
	}
	if mode != IsolationInProcess && mode != IsolationHost {
		return IsolationInProcess
	}
	return mode
}

// FormatRunsIn is official non-TTY "Runs in: … — …" (Rich markup stripped).
func FormatRunsIn(mode string, report IsolationReport) string {
	label := "Hermes process"
	if mode == IsolationHost {
		if report.HostReady() {
			label = "plugin host"
		} else {
			label = "refused (plugins.isolation: host)"
		}
	}
	return "Runs in: " + label + " — " + report.Summary()
}

var hostUnsupportedCtx = map[string]string{
	"register_login_backend":           "browser-vault fills hold a server-local context manager",
	"register_browser_page_backend":    "browser-vault fill scripts carry credentials that stay in the Hermes process",
	"register_platform":                "platform adapters run on the gateway's event loop with native SDK clients",
	"register_platform_handler":        "the handler factory receives the platform's native SDK client",
	"register_telegram_handler":        "the handler factory receives the native Telegram Application",
	"register_slack_action_handler":    "the callback receives native slack_bolt ack/body objects",
	"register_dashboard_auth_provider": "dashboard auth is owned by the launch process, not a profile",
	"register_approval_transport":      "approval transports hold the live approval request/response channel",
	"post_message":                     "the returned handle is bound to the gateway's event loop and live adapter",
	"apost_message":                    "the returned handle is bound to the gateway's event loop and live adapter",
	"fork_session":                     "the returned handle tracks a fork thread of the live session agent in the Hermes process",
	"post_card":                        "the card is admitted on the gateway's event loop into a session it owns",
	"apost_card":                       "the card is admitted on the gateway's event loop into a session it owns",
}

var skipAuditDirs = map[string]bool{
	"tests": true, "test": true, ".git": true, "__pycache__": true,
	"node_modules": true, ".venv": true, "venv": true, "docs": true,
}

var streamingMarkers = []string{
	"StreamingResponse", "EventSourceResponse", ".websocket(", "WebSocket",
}

// AuditPluginDir classifies a plugin directory without importing it (official
// audit_plugin_dir). Uses a Hermes-module alias/patch AST visitor (P11p) when
// gpython can parse the file; otherwise falls back to the P11h comment/string-
// stripped substring scan for unsupported ctx / direct registry needles.
func AuditPluginDir(pluginDir string) IsolationReport {
	initPath := filepath.Join(pluginDir, "__init__.py")
	st, err := os.Stat(initPath)
	if err != nil || !st.Mode().IsRegular() {
		return IsolationReport{Verdict: VerdictPortable}
	}

	var reasons []string
	kind := KindOf(pluginDir)
	if kind == "platform" {
		reasons = append(reasons, "kind 'platform': gateway platform adapters run in the Hermes process")
	}

	dashManifest := filepath.Join(pluginDir, "dashboard", "manifest.json")
	if st, err := os.Stat(dashManifest); err == nil && st.Mode().IsRegular() {
		raw, err := os.ReadFile(dashManifest)
		if err == nil && strings.Contains(string(raw), `"api"`) {
			apiSrc := readDashboardPy(pluginDir)
			if containsAny(apiSrc, streamingMarkers...) {
				reasons = append(reasons, "dashboard backend API streams (SSE/websocket); the host bridge buffers responses")
			}
		}
	}

	modelProvider := kind == "model-provider"
	for _, relPath := range listPluginPy(pluginDir) {
		abs := filepath.Join(pluginDir, relPath)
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
		rel := filepath.ToSlash(relPath)
		if astReasons, ok := auditPythonAST(rel, string(data), modelProvider); ok {
			reasons = append(reasons, astReasons...)
			continue
		}
		// Unparseable by gpython (f-strings/async/match): keep P11h strip-scan.
		code := stripPythonCommentsAndStrings(string(data))
		reasons = append(reasons, scanUnsupportedCtx(rel, code)...)
		reasons = append(reasons, scanDirectRegistry(rel, code, modelProvider)...)
	}

	reasons = dedupe(reasons)
	if len(reasons) > 0 {
		return IsolationReport{Verdict: VerdictInProcess, Reasons: reasons}
	}
	return IsolationReport{Verdict: VerdictHost}
}

func listPluginPy(root string) []string {
	var out []string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && (skipAuditDirs[name] || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".py") {
			return nil
		}
		if strings.HasPrefix(name, "test_") || name == "conftest.py" {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		out = append(out, rel)
		return nil
	})
	sort.Strings(out)
	return out
}

func readDashboardPy(pluginDir string) string {
	dash := filepath.Join(pluginDir, "dashboard")
	var b strings.Builder
	_ = filepath.WalkDir(dash, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".py") {
			return nil
		}
		if !underDir(pluginDir, path) {
			return nil
		}
		st, err := os.Lstat(path)
		if err != nil || st.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		data, err := os.ReadFile(path)
		if err == nil {
			b.Write(data)
		}
		return nil
	})
	return b.String()
}

func scanUnsupportedCtx(rel, code string) []string {
	var out []string
	for method, why := range hostUnsupportedCtx {
		needle := "." + method + "("
		if !strings.Contains(code, needle) {
			continue
		}
		out = append(out, rel+": ctx."+method+"(): "+why)
	}
	sort.Strings(out)
	return out
}

func scanDirectRegistry(rel, code string, modelProvider bool) []string {
	var out []string
	patterns := []struct {
		needle string
		msg    string
	}{
		{"tools.registry.register(", "calls tools.registry.register() directly instead of through ctx"},
		{"tools.registry.deregister(", "calls tools.registry.deregister() directly instead of through ctx"},
		{"gateway.platform_registry.register(", "calls gateway.platform_registry.register() directly instead of through ctx"},
	}
	for _, p := range patterns {
		if strings.Contains(code, p.needle) {
			out = append(out, rel+": "+p.msg)
		}
	}
	if !modelProvider && strings.Contains(code, "providers.register_provider(") {
		out = append(out, rel+": calls providers.register_provider() directly instead of through ctx")
	}
	return out
}

func containsAny(s string, markers ...string) bool {
	for _, m := range markers {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

func dedupe(xs []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(xs))
	for _, x := range xs {
		if seen[x] {
			continue
		}
		seen[x] = true
		out = append(out, x)
	}
	return out
}

// stripPythonCommentsAndStrings drops # comments and string literals so
// docstring mentions of ctx.register_platform do not count (same idea as
// schema memory AST fallback).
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
		b.WriteRune(r)
		i++
	}
	return b.String()
}
