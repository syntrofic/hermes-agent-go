// Package codexruntime projects Hermes MCP configuration into the managed
// section of Codex's TOML file. User-owned server declarations take precedence.
package codexruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const (
	startMarker = "# managed by hermes-agent — `hermes codex-runtime migrate` regenerates this section"
	endMarker   = "# end hermes-agent managed section"
	toolServer  = "hermes-tools"
	StdioArg    = "--codex-hermes-tools-stdio"
)

type Report struct {
	Target      string              `json:"target_path"`
	Migrated    []string            `json:"migrated"`
	Skipped     map[string][]string `json:"skipped_keys_per_server"`
	Plugins     []string            `json:"migrated_plugins"`
	QueryError  *string             `json:"plugin_query_error"`
	Permissions *string             `json:"wrote_permissions_default"`
	Preserved   []string            `json:"preserved_user_servers"`
	Errors      []string            `json:"errors"`
	Written     bool                `json:"written"`
	DryRun      bool                `json:"dry_run"`
}

func (r Report) JSON() string {
	b, _ := json.Marshal(r)
	var data map[string]any
	_ = json.Unmarshal(b, &data)
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	_ = enc.Encode(data)
	return out.String()
}
func (r Report) Summary() string {
	var lines []string
	add := func(s string, args ...any) { lines = append(lines, fmt.Sprintf(s, args...)) }
	if r.DryRun {
		add("(dry run) Would write %s", r.Target)
	} else if r.Written {
		add("Wrote %s", r.Target)
	}
	if len(r.Migrated) == 0 {
		add("No MCP servers found in Hermes config.")
	} else {
		add("Migrated %d MCP server(s):", len(r.Migrated))
		for _, s := range r.Migrated {
			note := ""
			if len(r.Skipped[s]) > 0 {
				note = " (skipped: " + strings.Join(r.Skipped[s], ", ") + ")"
			}
			add("  - %s%s", s, note)
		}
	}
	if len(r.Plugins) > 0 {
		add("Migrated %d native Codex plugin(s):", len(r.Plugins))
		for _, name := range r.Plugins {
			add("  - %s", name)
		}
	} else if r.QueryError != nil {
		add("Codex plugin discovery skipped: %s", *r.QueryError)
	}
	if r.Permissions != nil {
		add("Wrote default_permissions = %s", pyval.Repr(*r.Permissions))
	}
	if len(r.Preserved) > 0 {
		add("Kept %d user-owned MCP server(s) already in config.toml (Hermes projection skipped): %s", len(r.Preserved), strings.Join(r.Preserved, ", "))
	}
	for _, e := range r.Errors {
		add("⚠ %s", e)
	}
	return strings.Join(lines, "\n")
}

func truthy(x any) bool {
	switch v := x.(type) {
	case nil:
		return false
	case string:
		return v != ""
	case bool:
		return v
	case int64:
		return v != 0
	case float64:
		return v != 0
	case []any:
		return len(v) != 0
	case *pyval.Map:
		return v != nil && len(v.Keys) != 0
	}
	return true
}

func stringsMap(v any) *pyval.Map {
	m, _ := v.(*pyval.Map)
	out := pyval.NewMap()
	if m != nil {
		for _, k := range m.Keys {
			out.Set(k, pyval.Str(m.M[k]))
		}
	}
	return out
}
func translate(cfg *pyval.Map) (*pyval.Map, []string) {
	out := pyval.NewMap()
	if cfg == nil {
		return nil, nil
	}
	m := cfg.M
	var skipped []string
	if truthy(m["command"]) {
		if truthy(m["url"]) {
			skipped = append(skipped, "url (both command and url set; preferring stdio)")
		}
		out.Set("command", pyval.Str(m["command"]))
		if args, ok := m["args"].([]any); ok && len(args) > 0 {
			var list []string
			for _, v := range args {
				list = append(list, pyval.Str(v))
			}
			out.Set("args", list)
		}
		if truthy(m["env"]) {
			out.Set("env", stringsMap(m["env"]))
		}
		if truthy(m["cwd"]) {
			out.Set("cwd", pyval.Str(m["cwd"]))
		}
	} else if truthy(m["url"]) {
		out.Set("url", pyval.Str(m["url"]))
		if truthy(m["headers"]) {
			out.Set("http_headers", stringsMap(m["headers"]))
		}
		if m["transport"] == "sse" {
			skipped = append(skipped, "transport=sse (codex auto-negotiates)")
		}
	} else {
		return nil, []string{"no command or url field"}
	}
	for _, pair := range [][2]string{{"timeout", "tool_timeout_sec"}, {"connect_timeout", "startup_timeout_sec"}} {
		if val, ok := m[pair[0]]; ok {
			n, e := strconv.ParseFloat(strings.TrimSpace(pyval.Str(val)), 64)
			if b, ok := val.(bool); ok {
				n = 0
				if b {
					n = 1
				}
				e = nil
			}
			if e != nil {
				skipped = append(skipped, pair[0]+" (not numeric)")
			} else {
				out.Set(pair[1], n)
			}
		}
	}
	if m["enabled"] == false {
		out.Set("enabled", false)
	}
	for _, k := range cfg.Keys {
		switch k {
		case "command", "args", "env", "cwd", "url", "headers", "transport", "timeout", "connect_timeout", "enabled", "description":
		case "sampling":
			skipped = append(skipped, "sampling (no codex equivalent)")
		default:
			skipped = append(skipped, k+" (unknown Hermes key)")
		}
	}
	return out, skipped
}

var escape = strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\b", "\\b", "\t", "\\t", "\n", "\\n", "\f", "\\f", "\r", "\\r")

func quote(s string) string { return "\"" + escape.Replace(s) + "\"" }
func key(s string) string {
	if s == "" {
		return "\"\""
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return quote(s)
		}
	}
	return s
}
func value(v any) string {
	switch x := v.(type) {
	case string:
		return quote(x)
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return pyval.FloatRepr(x)
	case []string:
		var parts []string
		for _, s := range x {
			parts = append(parts, quote(s))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *pyval.Map:
		var parts []string
		for _, k := range x.Keys {
			parts = append(parts, key(k)+" = "+value(x.M[k]))
		}
		if len(parts) == 0 {
			return "{}"
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	}
	return fmt.Sprint(v)
}

func render(servers map[string]*pyval.Map, plugins []plugin, permissions string) string {
	lines := []string{startMarker}
	if len(servers)+len(plugins) == 0 && permissions == "" {
		return startMarker + "\n# (no MCP servers, plugins, or permissions configured by Hermes)\n" + endMarker + "\n"
	}
	if permissions != "" {
		lines = append(lines, "", "default_permissions = "+quote(":"+strings.TrimPrefix(permissions, ":")))
	}
	var names []string
	for name := range servers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		m := servers[name]
		lines = append(lines, "", "[mcp_servers."+key(name)+"]")
		for _, k := range m.Keys {
			lines = append(lines, key(k)+" = "+value(m.M[k]))
		}
	}
	plugins = slices.Clone(plugins)
	sort.Slice(plugins, func(i, j int) bool { return plugins[i].Name < plugins[j].Name })
	for _, p := range plugins {
		lines = append(lines, "", "[plugins."+key(p.Name)+"]", "enabled = "+value(p.Enabled))
	}
	return strings.Join(append(lines, "", endMarker, ""), "\n")
}
func tableLine(s string) bool {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "#")
	s = strings.TrimSpace(s)
	return strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") && !strings.Contains(s[:strings.IndexByte(s, ']')+1], "=")
}
func strip(text string, removePlugins bool) string {
	var out strings.Builder
	managed, plugin := false, false
	for _, line := range strings.SplitAfter(text, "\n") {
		bare := strings.TrimSuffix(line, "\n")
		s := strings.TrimLeft(bare, " \t")
		if bare == startMarker {
			managed = true
			continue
		}
		if managed {
			if bare == endMarker {
				managed = false
				continue
			}
			if !strings.HasPrefix(s, "[") || strings.HasPrefix(s, "[mcp_servers") || strings.HasPrefix(s, "[plugins") || strings.HasPrefix(s, "[permissions]") || strings.HasPrefix(s, "[permissions.") {
				continue
			}
			managed = false
		}
		if removePlugins && tableLine(s) {
			plugin = strings.HasPrefix(s, "[plugins.")
		}
		if !plugin {
			out.WriteString(line)
		}
	}
	return out.String()
}

func insert(user, managed string) string {
	if strings.TrimSpace(user) == "" {
		return managed
	}
	prefix, suffix := user, ""
	offset := 0
	for _, line := range strings.SplitAfter(user, "\n") {
		if strings.HasPrefix(strings.TrimLeft(line, " \t"), "[") {
			prefix = user[:offset]
			suffix = user[offset:]
			break
		}
		offset += len(line)
	}
	prefix = strings.TrimRight(prefix, "\n")
	if prefix != "" {
		prefix += "\n\n"
	}
	if suffix != "" {
		suffix = "\n" + suffix
	}
	return prefix + managed + suffix
}

func hermesServer(exe string) *pyval.Map {
	env := pyval.NewMap()
	root := os.Getenv("HERMES_HOME")
	for _, hint := range []string{"pytest-of-", "/pytest-", "/tmp/pytest", "/private/var/folders/"} {
		if strings.Contains(strings.ToLower(root), hint) {
			root = ""
		}
	}
	if root != "" {
		env.Set("HERMES_HOME", root)
	}
	env.Set("HERMES_QUIET", "1")
	env.Set("HERMES_REDACT_SECRETS", "true")
	m := pyval.NewMap()
	m.Set("command", exe)
	m.Set("args", []string{StdioArg})
	m.Set("env", env)
	m.Set("startup_timeout_sec", 30.0)
	m.Set("tool_timeout_sec", 600.0)
	return m
}

func publish(target string, old, data []byte) error {
	dir := filepath.Dir(target)
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(dir, ".config.toml.*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if st, err := os.Lstat(target); err == nil {
		if !st.Mode().IsRegular() {
			f.Close()
			return errors.New("target is not a regular file")
		}
		e = f.Chmod(st.Mode().Perm())
	}
	if e == nil {
		_, e = f.Write(data)
	}
	if e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	// A concurrently-created user config must not be replaced.
	if old == nil {
		return os.Link(f.Name(), target)
	}
	current, e := os.ReadFile(target)
	if e != nil || !bytes.Equal(current, old) {
		return errors.New("target changed during migration")
	}
	return os.Rename(f.Name(), target)
}

func Migrate(ctx context.Context, cfg *pyval.Map, root, exe string, dry bool) Report {
	target := filepath.Join(root, "config.toml")
	r := Report{Target: target, Migrated: []string{}, Skipped: map[string][]string{}, Plugins: []string{}, Preserved: []string{}, Errors: []string{}, DryRun: dry}
	raw := cfg.M["mcp_servers"]
	if !truthy(raw) {
		raw = pyval.NewMap()
	}
	source, ok := raw.(*pyval.Map)
	if !ok {
		r.Errors = append(r.Errors, "mcp_servers in Hermes config is not a dict; cannot migrate.")
		return r
	}
	servers := map[string]*pyval.Map{}
	for _, name := range source.Keys {
		node := source.M[name]
		if !truthy(node) {
			node = pyval.NewMap()
		}
		m, _ := node.(*pyval.Map)
		out, skips := translate(m)
		if out == nil {
			reason := strings.Join(skips, ", ")
			if reason == "" {
				reason = "no transport configured"
			}
			r.Errors = append(r.Errors, "server "+pyval.Repr(name)+" skipped: "+reason)
			continue
		}
		servers[name] = out
		r.Migrated = append(r.Migrated, name)
		if len(skips) > 0 {
			r.Skipped[name] = skips
		}
	}
	var plugins []plugin
	if !dry {
		binary := "codex"
		if model, ok := cfg.M["model"].(*pyval.Map); ok {
			if v, ok := model.M["codex_bin"].(string); ok && strings.TrimSpace(v) != "" {
				binary = strings.TrimSpace(v)
			}
		}
		var err error
		plugins, err = query(ctx, binary, root)
		if err != nil {
			reason := err.Error()
			r.QueryError = &reason
		}
		for _, p := range plugins {
			r.Plugins = append(r.Plugins, p.Name)
		}
	}
	permission := ":workspace"
	r.Permissions = &permission
	servers[toolServer] = hermesServer(exe)
	if !slices.Contains(r.Migrated, toolServer) {
		r.Migrated = append(r.Migrated, toolServer)
	}
	var existing []byte
	if st, e := os.Lstat(target); e == nil {
		if !st.Mode().IsRegular() {
			r.Errors = append(r.Errors, "could not read "+target+": expected a regular file")
			return r
		}
		existing, e = os.ReadFile(target)
		if e != nil || !utf8.Valid(existing) {
			r.Errors = append(r.Errors, "could not read "+target+": invalid or unreadable UTF-8")
			return r
		}
	} else if !os.IsNotExist(e) {
		r.Errors = append(r.Errors, "could not read "+target+": "+e.Error())
		return r
	}
	text := strings.ReplaceAll(strings.TrimPrefix(string(existing), "\ufeff"), "\r\n", "\n")
	user := strip(text, !dry && r.QueryError == nil)
	var parsed map[string]any
	if e := toml.Unmarshal([]byte(user), &parsed); e == nil {
		owned, _ := parsed["mcp_servers"].(map[string]any)
		for name := range owned {
			if _, ok := servers[name]; ok {
				delete(servers, name)
				r.Migrated = slices.DeleteFunc(r.Migrated, func(s string) bool { return s == name })
				r.Preserved = append(r.Preserved, name)
			}
		}
		sort.Strings(r.Preserved)
	}
	next := insert(user, render(servers, plugins, permission))
	if e := toml.Unmarshal([]byte(next), &map[string]any{}); e != nil {
		r.Errors = append(r.Errors, fmt.Sprintf("refusing to write %s: rendered config is not valid TOML (%v)", target, e))
		return r
	}
	if !dry {
		if e := publish(target, existing, []byte(next)); e != nil {
			r.Errors = append(r.Errors, "could not write "+target+": "+e.Error())
		} else {
			r.Written = true
		}
	}
	return r
}
