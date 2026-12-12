package mcp

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Server is one official mcp_servers.<name> entry (stdio command/args or HTTP url).
type Server struct {
	Auth, ProfileHome string
	CWD               string
	Strict            bool
	Name              string
	Command           string
	Args              []string
	URL               string
	HasURL            bool
	Env               map[string]string
	Headers           map[string]string
	Enabled           any
	Disabled          any
	Include           any
	Exclude           any
}

var envVarPattern = regexp.MustCompile(`\$\{([^}]+)\}`)

var trueWords = map[string]bool{"true": true, "1": true, "yes": true, "on": true}
var falseWords = map[string]bool{"false": true, "0": true, "no": true, "off": true}

// ParseBoolish is official _parse_boolish: absent/null/unparseable uses default.
func ParseBoolish(value any, defaultV bool) bool {
	if value == nil {
		return defaultV
	}
	switch v := value.(type) {
	case bool:
		return v
	case int:
		return v != 0
	case int64:
		return v != 0
	case float64:
		return v != 0
	case string:
		lowered := strings.ToLower(strings.TrimSpace(v))
		if trueWords[lowered] {
			return true
		}
		if falseWords[lowered] {
			return false
		}
	}
	return defaultV
}

// ServerEnabled is official mcp_server_enabled: absent enabled is on; legacy disabled wins.
func ServerEnabled(s Server) bool {
	return ParseBoolish(s.Enabled, true) && !ParseBoolish(s.Disabled, false)
}

// ToolFilters returns (include, exclude, includePresent). include: [] is a real empty whitelist.
func ToolFilters(s Server) (include []string, exclude []string, includePresent bool) {
	if s.Include != nil {
		includePresent = true
		include = stringList(s.Include)
	}
	exclude = stringList(s.Exclude)
	return include, exclude, includePresent
}

func stringList(v any) []string {
	switch x := v.(type) {
	case []string:
		return append([]string(nil), x...)
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			out = append(out, fmt.Sprint(item))
		}
		return out
	default:
		return nil
	}
}

// ServersFromUserConfig reads raw mcp_servers (no interpolation; list typography must not expand secrets).
func ServersFromUserConfig(root *pyval.Map) []Server {
	if root == nil {
		return nil
	}
	raw, ok := root.Get("mcp_servers")
	if !ok || raw == nil {
		return nil
	}
	m, ok := raw.(*pyval.Map)
	if !ok {
		return nil
	}
	var out []Server
	for _, name := range m.Keys {
		cfg, _ := m.Get(name)
		cm, ok := cfg.(*pyval.Map)
		if !ok || cm == nil {
			continue
		}
		out = append(out, serverFromMap(name, cm))
	}
	return out
}

func serverFromMap(name string, cm *pyval.Map) Server {
	s := Server{Name: name, Env: map[string]string{}, Headers: map[string]string{}}
	s.Auth, _ = cm.M["auth"].(string)
	if v, ok := cm.Get("command"); ok && v != nil {
		s.Command = fmt.Sprint(v)
	}
	if v, ok := cm.Get("args"); ok {
		s.Args = stringList(v)
	}
	if v, ok := cm.Get("url"); ok {
		s.HasURL = true
		if v != nil {
			s.URL = fmt.Sprint(v)
		}
	}
	if v, ok := cm.Get("enabled"); ok {
		s.Enabled = v
	}
	if v, ok := cm.Get("disabled"); ok {
		s.Disabled = v
	}
	if v, ok := cm.Get("env"); ok {
		if em, ok := v.(*pyval.Map); ok {
			for _, k := range em.Keys {
				if ev, ok := em.Get(k); ok && ev != nil {
					s.Env[k] = fmt.Sprint(ev)
				}
			}
		}
	}
	if v, ok := cm.Get("headers"); ok {
		if hm, ok := v.(*pyval.Map); ok {
			for _, k := range hm.Keys {
				if hv, ok := hm.Get(k); ok && hv != nil {
					s.Headers[k] = fmt.Sprint(hv)
				}
			}
		}
	}
	if v, ok := cm.Get("tools"); ok {
		if tm, ok := v.(*pyval.Map); ok {
			if inc, ok := tm.Get("include"); ok {
				s.Include = inc
			}
			if exc, ok := tm.Get("exclude"); ok {
				s.Exclude = exc
			}
		}
	}
	return s
}

func envRefName(ref string) string {
	ref = strings.TrimSpace(ref)
	if strings.HasPrefix(ref, "env:") {
		ref = strings.TrimSpace(ref[len("env:"):])
	}
	return ref
}

func lookupEnv(getenv func(string) string, name string) string {
	if getenv == nil {
		return ""
	}
	return getenv(name)
}

// Interpolate resolves official ${VAR} / Cursor ${env:VAR} placeholders.
// Unset or empty vars keep the literal placeholder.
func Interpolate(s Server, getenv func(string) string) Server {
	out := s
	out.Command = interpolateString(s.Command, getenv)
	out.URL = interpolateString(s.URL, getenv)
	if s.Args != nil {
		out.Args = make([]string, len(s.Args))
		for i, a := range s.Args {
			out.Args[i] = interpolateString(a, getenv)
		}
	}
	out.Env = interpolateMap(s.Env, getenv)
	out.Headers = interpolateMap(s.Headers, getenv)
	return out
}

func interpolateMap(in map[string]string, getenv func(string) string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = interpolateString(v, getenv)
	}
	return out
}

func interpolateString(text string, getenv func(string) string) string {
	if !envVarPattern.MatchString(text) {
		return text
	}
	return envVarPattern.ReplaceAllStringFunc(text, func(m string) string {
		sub := envVarPattern.FindStringSubmatch(m)
		if len(sub) < 2 {
			return m
		}
		resolved := lookupEnv(getenv, envRefName(sub[1]))
		if resolved == "" {
			return m
		}
		return resolved
	})
}

// UnresolvedRemoteRefs is official _require_rendered_remote typography, or "".
func UnresolvedRemoteRefs(s Server) string {
	if !s.HasURL {
		return ""
	}
	values := []string{s.URL}
	for _, v := range s.Headers {
		values = append(values, v)
	}
	seen := map[string]bool{}
	var refs []string
	for _, value := range values {
		for _, m := range envVarPattern.FindAllStringSubmatch(value, -1) {
			if !seen[m[1]] {
				seen[m[1]] = true
				refs = append(refs, m[1])
			}
		}
	}
	if len(refs) == 0 {
		return ""
	}
	// Official uses sorted unique raw ${...} bodies.
	sortStrings(refs)
	parts := make([]string, len(refs))
	for i, r := range refs {
		parts[i] = "${" + r + "}"
	}
	return fmt.Sprintf("MCP server '%s': %s in url/headers is not set in this profile's .env or secret source",
		s.Name, strings.Join(parts, ", "))
}

func sortStrings(ss []string) {
	for i := 1; i < len(ss); i++ {
		for j := i; j > 0 && ss[j] < ss[j-1]; j-- {
			ss[j], ss[j-1] = ss[j-1], ss[j]
		}
	}
}

// Issues after interpolation: security + unresolved remote refs. Fail closed before spawn.
func SpawnIssues(s Server, getenv func(string) string) []string {
	rendered := Interpolate(s, getenv)
	if msg := UnresolvedRemoteRefs(rendered); msg != "" {
		return []string{msg}
	}
	return ValidateServerEntry(rendered.Name, rendered.Command, rendered.Args, rendered.Env)
}
