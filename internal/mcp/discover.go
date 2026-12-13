package mcp

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official defaults from hermes_cli/config_defaults.py (v0.23.6).
const (
	DefaultDiscoveryTimeout            = 1500 * time.Millisecond
	DefaultSingleQueryDiscoveryTimeout = 15 * time.Second
)

// Fail is one official discovery failure: "{name} ({reason})" in the summary line.
type Fail struct {
	Name   string
	Reason string
}

// Skip is a server that was not spawned (disabled, HTTP/SSE, allowlist, safe mode).
type Skip struct {
	Name   string
	Reason string
}

// DiscoverOpts controls a fail-closed stdio discovery pass.
type DiscoverOpts struct {
	// Servers, when nil, are loaded from the user config.yaml (raw; interpolation happens at spawn).
	Servers []Server
	Getenv  func(string) string
	// Timeout bounds the whole pass. Zero uses mcp_single_query_discovery_timeout (15s) when
	// SingleQuery is set, otherwise mcp_discovery_timeout (1.5s).
	Timeout     time.Duration
	SingleQuery bool
	// AllowNames is official -t/--toolsets: nil/empty/"all"/"*" means every configured server.
	// Built-in toolset names that do not match a server key simply spawn nothing for those tokens.
	AllowNames []string
}

// Result is one discovery pass. Runtime is never nil; Close it to stop children.
type Result struct {
	Runtime *Runtime
	Started []string
	Failed  []Fail
	Skipped []Skip
}

// Summary is official _log_summary typography:
// "MCP: registered N tool(s) from M server(s) (K failed: name (reason); ...)".
// It is for tests and logs; oneshot must not print it on stdout (that would pollute the reply).
func (r *Result) Summary() string {
	if r == nil {
		return "MCP: registered 0 tool(s) from 0 server(s)"
	}
	nTools := 0
	if r.Runtime != nil {
		nTools = len(r.Runtime.PrefixedNames())
	}
	summary := fmt.Sprintf("MCP: registered %d tool(s) from %d server(s)", nTools, len(r.Started))
	if len(r.Failed) > 0 {
		parts := make([]string, len(r.Failed))
		for i, f := range r.Failed {
			parts[i] = fmt.Sprintf("%s (%s)", f.Name, SanitizeError(f.Reason))
		}
		summary += fmt.Sprintf(" (%d failed: %s)", len(r.Failed), strings.Join(parts, "; "))
	}
	return summary
}

func (r *Result) Close() {
	if r != nil && r.Runtime != nil {
		r.Runtime.Close()
	}
}

// Discover loads enabled MCP servers (stdio and HTTP/SSE), connects them, and
// registers tools/list into a Runtime. Suspicious or unvalidated entries are
// skipped or recorded as official failures, never spawned.
func Discover(ctx context.Context, opts DiscoverOpts) *Result {
	out := &Result{Runtime: NewRuntime()}
	if ctx == nil {
		ctx = context.Background()
	}
	if safeModeEnabled(opts.Getenv) {
		out.Skipped = append(out.Skipped, Skip{Name: "*", Reason: "safe mode"})
		return out
	}
	servers := opts.Servers
	if servers == nil {
		configPath := home.ConfigPath()
		user, err := config.LoadUser(configPath)
		if err != nil {
			out.Failed = append(out.Failed, Fail{Name: "config", Reason: "failed to load config.yaml"})
			return out
		}
		servers = ServersFromUserConfig(user)
		for i := range servers {
			servers[i].ProfileHome = filepath.Dir(configPath)
		}
	}
	getenv := opts.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	allow, filtered := allowSet(opts.AllowNames)
	timeout := opts.Timeout
	if timeout <= 0 {
		if opts.SingleQuery {
			timeout = singleQueryDiscoveryTimeout()
		} else {
			timeout = discoveryTimeout()
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	for _, s := range servers {
		if ctx.Err() != nil {
			out.Failed = append(out.Failed, Fail{Name: s.Name, Reason: "MCP discovery timed out"})
			continue
		}
		if filtered && !allow[s.Name] {
			out.Skipped = append(out.Skipped, Skip{Name: s.Name, Reason: "not in --toolsets filter"})
			continue
		}
		if !ServerEnabled(s) {
			out.Skipped = append(out.Skipped, Skip{Name: s.Name, Reason: "disabled"})
			continue
		}
		if s.HasURL {
			rendered := Interpolate(s, getenv)
			if msg := UnresolvedRemoteRefs(rendered); msg != "" {
				out.Failed = append(out.Failed, Fail{Name: s.Name, Reason: msg})
				continue
			}
			if _, err := ValidateRemoteURL(s.Name, rendered.URL); err != nil {
				out.Failed = append(out.Failed, Fail{Name: s.Name, Reason: err.Error()})
				continue
			}
			sess, err := Connect(ctx, rendered, getenv)
			if err != nil {
				out.Failed = append(out.Failed, Fail{Name: s.Name, Reason: SanitizeError(err.Error())})
				continue
			}
			addDiscovered(out.Runtime, sess, s)
			out.Started = append(out.Started, s.Name)
			continue
		}
		if issues := SpawnIssues(s, getenv); len(issues) > 0 {
			out.Failed = append(out.Failed, Fail{Name: s.Name, Reason: strings.Join(issues, "; ")})
			continue
		}
		sess, err := Connect(ctx, s, getenv)
		if err != nil {
			out.Failed = append(out.Failed, Fail{Name: s.Name, Reason: SanitizeError(err.Error())})
			continue
		}
		addDiscovered(out.Runtime, sess, s)
		out.Started = append(out.Started, s.Name)
	}
	return out
}

func MatchToolFilter(name string, patterns []string) bool {
	for _, pattern := range patterns {
		if name == pattern {
			return true
		}
		if match, _ := path.Match(pattern, name); match {
			return true
		}
	}
	return false
}

func addDiscovered(r *Runtime, sess *Session, s Server) {
	include, exclude, whitelist := ToolFilters(s)
	sess.Tools = slices.DeleteFunc(sess.Tools, func(t Tool) bool {
		return whitelist && !MatchToolFilter(t.Name, include) || MatchToolFilter(t.Name, exclude)
	})
	r.Add(sess)
}

// View holds non-owning references to a subset of live connections. Its
// caller holds a lease on the source runtime until the turn ends.
func (r *Runtime) View(allowNames []string) *Runtime {
	allow, filtered := allowSet(allowNames)
	view := NewRuntime()
	r.mu.Lock()
	defer r.mu.Unlock()
	for name, s := range r.sessions {
		if s != nil && (!filtered || allow[name]) {
			view.Add(&Session{
				Name: name, Tools: s.Tools, ProfileHome: s.ProfileHome,
				call: s.call, callRaw: s.callRaw,
			})
		}
	}
	return view
}

// ParseToolsets is official set_mcp_server_filter: "all"/"*" / empty means no filter.
func ParseToolsets(raw string) []string {
	var names []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			names = append(names, part)
		}
	}
	for _, n := range names {
		if n == "all" || n == "*" {
			return nil
		}
	}
	return names
}

func allowSet(names []string) (map[string]bool, bool) {
	if len(names) == 0 {
		return nil, false
	}
	m := map[string]bool{}
	for _, n := range names {
		if n == "all" || n == "*" {
			return nil, false
		}
		m[n] = true
	}
	return m, true
}

func safeModeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	return envEnabled(getenv("HERMES_SAFE_MODE")) || envEnabled(getenv("HERMES_IGNORE_USER_CONFIG"))
}

func envEnabled(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func singleQueryDiscoveryTimeout() time.Duration {
	return durationConfigKey("mcp_single_query_discovery_timeout", DefaultSingleQueryDiscoveryTimeout)
}

func discoveryTimeout() time.Duration {
	return durationConfigKey("mcp_discovery_timeout", DefaultDiscoveryTimeout)
}

func durationConfigKey(key string, fallback time.Duration) time.Duration {
	cfg, err := config.Load(home.ConfigPath())
	if err != nil || cfg == nil {
		return fallback
	}
	v, ok := cfg.Get(key)
	if !ok {
		return fallback
	}
	d := durationValue(v, fallback)
	if d <= 0 {
		return fallback
	}
	return d
}

func durationValue(v any, fallback time.Duration) time.Duration {
	switch n := v.(type) {
	case time.Duration:
		return n
	case float64:
		return time.Duration(n * float64(time.Second))
	case float32:
		return time.Duration(float64(n) * float64(time.Second))
	case int:
		return time.Duration(n) * time.Second
	case int64:
		return time.Duration(n) * time.Second
	case string:
		s := strings.TrimSpace(n)
		if s == "" || s == "None" || s == "null" {
			return fallback
		}
		if f, err := parseSimpleFloat(s); err == nil {
			return time.Duration(f * float64(time.Second))
		}
	default:
		if f, err := parseSimpleFloat(pyval.Str(v)); err == nil {
			return time.Duration(f * float64(time.Second))
		}
	}
	return fallback
}

func parseSimpleFloat(s string) (float64, error) {
	var f float64
	_, err := fmt.Sscanf(s, "%f", &f)
	return f, err
}
