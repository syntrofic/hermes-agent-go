// Package diagnostics implements the offline setup report and the separate
// allowlisted public and private debug collection paths.
package diagnostics

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
	"github.com/syntrofic/hermes-agent-go/internal/version"
	"golang.org/x/sys/unix"
)

//go:embed catalog.json
var data []byte

// Catalog contains only pinned upstream labels, never names from local
// extensions, Python paths, runtime services, or log content.
var Catalog struct {
	Usage, Redaction, Public, Private, LogsHint, Summary string
	Modules, Exceptions, Routes, LogNames, Full          []string
	Keys, Platforms, Fields                              [][2]string
	ClientLogs                                           map[string]string
}

func init() {
	if e := json.Unmarshal(data, &Catalog); e != nil {
		panic(e)
	}
}
func system() string {
	var info unix.Utsname
	if e := unix.Uname(&info); e == nil {
		return strings.Join([]string{unix.ByteSliceToString(info.Sysname[:]), unix.ByteSliceToString(info.Release[:]), unix.ByteSliceToString(info.Machine[:])}, " ")
	}
	return runtime.GOOS + " " + runtime.GOARCH
}

func value(m *pyval.Map, keys ...string) string {
	if m != nil {
		for _, k := range keys {
			if v, ok := m.M[k].(string); ok && v != "" {
				return v
			}
		}
	}
	return ""
}
func section(m *pyval.Map, key string) *pyval.Map {
	if child, ok := m.M[key].(*pyval.Map); ok {
		return child
	}
	return pyval.NewMap()
}
func or(v, def string) string {
	if v != "" {
		return v
	}
	return def
}
func modelAndProvider(m *pyval.Map) (string, string) {
	model := section(m, "model")
	name := value(model, "default", "model", "name")
	if name == "" {
		name = value(m, "model")
	}
	return or(name, "(not set)"), or(value(model, "provider"), "(auto)")
}

func apiKeyLines(env map[string]string, pool map[string]bool, show bool) []string {
	var out []string
	for _, p := range Catalog.Keys {
		raw := env[p[0]]
		if raw == "" {
			raw = os.Getenv(p[0])
		}
		status := "not set"
		if raw != "" {
			status = "set"
			if show {
				status = config.MaskSecret(raw)
			}
			if env[p[0]] == "" {
				status += " (shell only — not in .env; managed/desktop backend may not see it)"
			}
		} else if pool[p[0]] {
			status = "set (auth pool)"
		}
		out = append(out, fmt.Sprintf("  %-20s %s", p[1], status))
	}
	return out
}
func projectFallback(v any) []any {
	values, _ := v.([]any)
	if m, ok := v.(*pyval.Map); ok {
		values = []any{m}
	}
	out := []any{}
	for _, raw := range values {
		m, ok := raw.(*pyval.Map)
		if !ok {
			continue
		}
		item := pyval.NewMap()
		for _, k := range Catalog.Routes {
			val := m.M[k]
			if k == "max_tokens" {
				switch val.(type) {
				case int, int64, float64:
					item.Set(k, val)
				}
			} else if s, ok := val.(string); ok {
				item.Set(k, s)
			}
		}
		if key := m.M["api_key"]; key != nil && key != "" && key != false {
			item.Set("credential_source", "inline")
		}
		out = append(out, item)
	}
	return out
}
func overrides(cfg *pyval.Map) []string {
	var lines []string
	defaults := config.Defaults()
	for _, field := range Catalog.Fields {
		parent, key := field[0], field[1]
		val := section(cfg, parent).M[key]
		if val == nil || isContainer(val) {
			continue
		}
		if !reflect.DeepEqual(section(defaults, parent).M[key], val) {
			lines = append(lines, "  "+parent+"."+key+": "+pyval.Str(val))
		}
	}
	if sets, ok := cfg.M["toolsets"].([]any); ok && !reflect.DeepEqual(sets, defaults.M["toolsets"]) {
		lines = append(lines, "  toolsets: "+pyval.Str(sets))
	}
	if projected := projectFallback(cfg.M["fallback_providers"]); len(projected) > 0 {
		lines = append(lines, "  fallback_providers: "+redact.DebugSupportText(pyval.Str(projected)))
	}
	return lines
}
func isContainer(v any) bool {
	switch v.(type) {
	case *pyval.Map, []any:
		return true
	}
	return false
}
func cronSummary() string {
	b, e := os.ReadFile(filepath.Join(home.Dir(), "cron", "jobs.json"))
	if os.IsNotExist(e) {
		return "0"
	}
	var doc struct{ Jobs []struct{ Enabled *bool } }
	if e != nil || json.Unmarshal([]byte(strings.TrimPrefix(string(b), "\ufeff")), &doc) != nil {
		return "(error reading)"
	}
	count := 0
	for _, job := range doc.Jobs {
		if job.Enabled == nil || *job.Enabled {
			count++
		}
	}
	return fmt.Sprintf("%d active / %d total", count, len(doc.Jobs))
}
func countSkills() int {
	root := filepath.Join(home.Dir(), "skills")
	n := 0
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, e error) error {
		if e == nil && d.Type().IsRegular() && d.Name() == "SKILL.md" && !skills.IsExcludedSkillPath(path, root) {
			n++
		}
		return nil
	})
	return n
}
func gatewayStatus() string {
	state := gateway.ProbeHome(home.Dir())
	if !state.Running {
		return "stopped (" + state.Manager + ")"
	}
	pid := ""
	if len(state.PIDs) > 0 {
		pid = fmt.Sprintf(", pid %d", state.PIDs[0])
	}
	return "running (" + state.Manager + pid + ")"
}

func Dump(showKeys bool, pool map[string]bool) string {
	cfg, e := config.Load(home.ConfigPath())
	if e != nil {
		cfg = pyval.NewMap()
	}
	env := dotenv.ParseFile(home.EnvPath())
	get := func(k string) string { return or(env[k], os.Getenv(k)) }
	var platforms []string
	for _, p := range Catalog.Platforms {
		if get(p[1]) != "" {
			platforms = append(platforms, p[0])
		}
	}
	var sets []string
	if raw, ok := cfg.M["toolsets"].([]any); ok {
		for _, s := range raw {
			if n, ok := s.(string); ok {
				sets = append(sets, n)
			}
		}
	} else {
		sets = []string{"hermes-cli"}
	}
	model, provider := modelAndProvider(cfg)
	backend := or(value(section(cfg, "terminal"), "backend"), "local")
	if override := strings.TrimSpace(strings.ToLower(get("TERMINAL_ENV"))); override != "" && !strings.EqualFold(backend, override) {
		backend = override + "  (TERMINAL_ENV overrides config.yaml terminal.backend=" + backend + ")"
	}
	commit := version.Commit
	if len(commit) > 8 {
		commit = commit[:8]
	}
	lines := []string{
		"--- hermes dump ---",
		"version:          " + version.Version + " [" + commit + "]",
		"os:               " + system(),
		"go:               " + runtime.Version(),
		"profile:          " + gateway.ActiveProfileName(),
		"hermes_home:      " + home.Display(),
		"model:            " + model,
		"provider:         " + provider,
		"terminal:         " + backend,
		"", "api_keys:",
	}
	lines = append(lines, apiKeyLines(env, pool, showKeys)...)
	lines = append(lines, "", "features:",
		"  toolsets:           "+or(strings.Join(sets, ", "), "(default)"),
		fmt.Sprintf("  mcp_servers:        %d", len(section(section(cfg, "mcp"), "servers").Keys)),
		"  memory_provider:    "+or(value(section(cfg, "memory"), "provider"), "built-in"),
		"  gateway:            "+gatewayStatus(),
		"  platforms:          "+or(strings.Join(platforms, ", "), "none"),
		"  cron_jobs:          "+cronSummary(),
		fmt.Sprintf("  skills:             %d", countSkills()))
	if changes := overrides(cfg); len(changes) > 0 {
		lines = append(lines, "", "config_overrides:")
		lines = append(lines, changes...)
	}
	return strings.Join(append(lines, "--- end dump ---"), "\n") + "\n"
}
