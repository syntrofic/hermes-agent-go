// Package mcpadmin shares the profile-scoped MCP management contract between
// the local dashboard and the TUI. No process environment is switched here.
package mcpadmin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

type Response = map[string]any
type Failure struct {
	RPC, HTTP int
	Message   string
}

func (f *Failure) Error() string { return f.Message }
func failure(rpc int, msg string) *Failure {
	code := 400
	switch rpc {
	case 4064:
		code = 404
	case 4090:
		code = 409
	}
	return &Failure{rpc, code, msg}
}

type Scope struct {
	Home      string
	Dashboard bool
	Pool      *Pool
}
type state struct {
	Scope
	entries, configured *pyval.Map
	owners              map[string]string
}

func (p Scope) configPath() string                    { return filepath.Join(p.Home, "config.yaml") }
func (p Scope) envPath() string                       { return filepath.Join(p.Home, ".env") }
func (p Scope) storage(name string) *mcp.TokenStorage { return mcp.TokenStorageAt(p.Home, name) }
func (p Scope) env() func(string) string {
	vals := dotenv.ParseFile(p.envPath())
	launch := filepath.Clean(p.Home) == filepath.Clean(home.Dir())
	return func(key string) string {
		if key == "HERMES_SAFE_MODE" || key == "HERMES_IGNORE_USER_CONFIG" {
			return os.Getenv(key)
		}
		if val, ok := vals[key]; ok {
			return val
		}
		if launch {
			return os.Getenv(key)
		}
		return ""
	}
}
func (p Scope) Allowed() bool {
	return !mcp.ParseBoolish(os.Getenv("HERMES_SAFE_MODE"), false) && !mcp.ParseBoolish(os.Getenv("HERMES_IGNORE_USER_CONFIG"), false)
}
func fileOK(path string) bool {
	st, err := os.Lstat(path)
	return os.IsNotExist(err) || err == nil && st.Mode().IsRegular()
}
func (p Scope) load() (*state, *Failure) {
	if p.Home == "" || !fileOK(p.configPath()) || !fileOK(p.envPath()) {
		return nil, failure(5024, "invalid MCP profile files")
	}
	cfg, err := config.LoadUser(p.configPath())
	if err != nil {
		return nil, failure(5024, "failed to read profile config.yaml")
	}
	st := &state{Scope: p, configured: obj(cfg.M["mcp_servers"]), entries: pyval.NewMap(), owners: map[string]string{}}
	for _, name := range st.configured.Keys {
		if entry, ok := mcp.LookupServer(st.configured, name); ok {
			st.entries.Set(name, entry)
		}
	}
	decl, owners := plugins.PortableMCPConfigs(p.Home)
	names := make([]string, 0, len(decl))
	for n := range decl {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		if _, ok := st.configured.Get(name); ok {
			continue
		}
		entry := FromMap(decl[name])
		if len(mcp.ValidateOrWarnIssues(name, entry)) == 0 {
			st.entries.Set(name, entry)
			st.owners[name] = owners[name]
		}
	}
	return st, nil
}
func FromMap(in map[string]any) *pyval.Map {
	b, _ := json.Marshal(in)
	v, _ := pyval.FromJSON(b)
	return obj(v)
}
func obj(v any) *pyval.Map {
	if m, ok := v.(*pyval.Map); ok && m != nil {
		return m
	}
	return pyval.NewMap()
}
func txt(v any) string { s, _ := v.(string); return strings.TrimSpace(s) }
func plain(v any) any {
	switch x := v.(type) {
	case *pyval.Map:
		out := Response{}
		for k, val := range x.M {
			out[k] = plain(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = plain(val)
		}
		return out
	}
	return v
}
func optional(s string) any {
	if s == "" {
		return nil
	}
	return s
}
func (s *state) entry(name string, write bool) (*pyval.Map, *Failure) {
	label := "server"
	if s.Dashboard {
		label = "Server"
	}
	if write && s.owners[name] != "" {
		return nil, failure(4090, fmt.Sprintf("%s '%s' is provided by plugin '%s' and cannot be modified", label, name, s.owners[name]))
	}
	entry, ok := mcp.LookupServer(s.entries, name)
	if !ok {
		return nil, failure(4064, fmt.Sprintf("%s '%s' not found", label, name))
	}
	return entry, nil
}
func (s *state) server(name string, entry *pyval.Map) mcp.Server {
	srv := mcp.ServerFromEntry(name, entry)
	srv.ProfileHome = s.Home
	srv.Strict = true
	return srv
}
func (s *state) summary(name string, entry *pyval.Map, status bool) Response {
	srv := s.server(name, entry)
	transport := "unknown"
	if srv.URL != "" {
		transport = "http"
	} else if srv.Command != "" {
		transport = "stdio"
	}
	source := "config"
	if s.owners[name] != "" {
		source = "plugin"
	}
	row := Response{"name": name, "transport": transport, "source": source, "plugin": optional(s.owners[name])}
	if status {
		row["transport"] = "stdio"
		if srv.HasURL {
			row["transport"] = "http"
			if v := txt(entry.M["transport"]); v != "" {
				row["transport"] = v
			}
		}
		s.cachedStatus(srv, row)
		return row
	}
	row["enabled"] = mcp.ServerEnabled(srv)
	row["url"] = entry.M["url"]
	if srv.URL != "" {
		row["url"] = redactAddress(srv.URL)
	}
	row["command"] = entry.M["command"]
	row["args"] = append([]string{}, srv.Args...)
	row["tools"] = plain(entry.M["tools"])
	auth := srv.Auth
	for k := range srv.Headers {
		if auth == "" && strings.EqualFold(k, "Authorization") {
			auth = "header"
		}
	}
	row["auth"] = optional(auth)
	if s.Dashboard {
		masked := map[string]string{}
		rendered := mcp.Interpolate(srv, s.env())
		for key, value := range srv.Env {
			if s.owners[name] == "" {
				value = rendered.Env[key]
			}
			masked[key] = config.MaskSecret(value)
		}
		row["env"] = masked
	} else {
		keys := make([]string, 0, len(srv.Env))
		for k := range srv.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		row["env"] = keys
		row["oauth_tokens_present"] = nil
		if auth == "oauth" {
			row["oauth_tokens_present"] = s.storage(name).HasCachedTokens()
		}
	}
	return row
}
func redactAddress(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "[REDACTED]"
	}
	if u.User == nil && u.RawQuery == "" && u.Fragment == "" {
		return raw
	}
	u.User = nil
	u.Fragment = ""
	if u.RawQuery != "" {
		u.RawQuery = "REDACTED"
	}
	return u.String()
}
func (p Scope) List(status bool) (Response, *Failure) {
	st, err := p.load()
	if err != nil {
		return nil, err
	}
	names := mcp.ServerNames(st.entries)
	if !status {
		sort.Strings(names)
	}
	rows := make([]Response, 0, len(names))
	for _, name := range names {
		entry, _ := mcp.LookupServer(st.entries, name)
		rows = append(rows, st.summary(name, entry, status))
	}
	out := Response{"servers": rows}
	if status {
		out["checked_at"] = time.Now().UnixMilli()
	}
	return out, nil
}
func (p Scope) Probe(ctx context.Context, name string) (Response, *Failure) {
	st, err := p.load()
	if err != nil {
		return nil, err
	}
	entry, err := st.entry(name, false)
	if err != nil {
		return nil, err
	}
	if !p.Allowed() {
		return nil, failure(4001, "MCP is disabled in safe mode")
	}
	srv := st.server(name, entry)
	reply := Response{"ok": false, "tools": []Response{}}
	if !p.Dashboard {
		reply["oauth_needed"] = srv.Auth == "oauth"
		reply["oauth_tokens_present"] = nil
		if srv.Auth == "oauth" {
			reply["oauth_tokens_present"] = p.storage(name).HasCachedTokens()
		}
	}
	if srv.Auth == "oauth" && !p.storage(name).HasCachedTokens() {
		reply["error"] = "OAuth authentication required — no token found."
		return reply, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	env := p.env()
	if st.owners[name] != "" {
		env = func(string) string { return "" }
	}
	rendered := mcp.Interpolate(srv, env)
	if msg := mcp.UnresolvedRemoteRefs(rendered); msg != "" {
		reply["error"] = mcp.SanitizeError(msg)
		return reply, nil
	}
	session, e := mcp.Connect(ctx, srv, env)
	if e != nil {
		msg := mcp.SanitizeError(e.Error())
		for _, headers := range []map[string]string{rendered.Headers, rendered.Env} {
			for _, v := range headers {
				if v != "" {
					msg = strings.ReplaceAll(msg, v, "[REDACTED]")
				}
			}
		}
		if srv.URL != "" {
			msg = strings.ReplaceAll(msg, rendered.URL, redactAddress(rendered.URL))
		}
		reply["error"] = msg
		return reply, nil
	}
	defer session.Close()
	reply["prompts"], reply["resources"] = session.InventoryCounts(ctx, mcp.ParseBoolish(obj(entry.M["tools"]).M["prompts"], true), mcp.ParseBoolish(obj(entry.M["tools"]).M["resources"], true))
	reply["ok"] = true
	reply["tools"] = toolRows(session, p.Dashboard)
	return reply, nil
}
func toolRows(session *mcp.Session, schema bool) []Response {
	tools := make([]Response, 0, len(session.Tools))
	for _, t := range session.Tools {
		description := t.Description
		if utf8.RuneCountInString(description) > 80 {
			description = string([]rune(description)[:77]) + "..."
		}
		row := Response{"name": t.Name, "description": description}
		if schema {
			full := t.Description
			if full == "" {
				full = "MCP tool " + t.Name + " from " + session.Name
			}
			params := t.InputSchema
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			wire, _ := json.Marshal(Response{"name": mcp.PrefixedToolName(session.Name, t.Name), "description": full, "parameters": params})
			row["schema_chars"] = len(asciiJSON(string(wire)))
		}
		tools = append(tools, row)
	}
	return tools
}

// Protect read-modify-write spans across both transports. Never keep this lock
// across a network request, subprocess, OAuth wait or user interaction.
var writeMu sync.Mutex

func (s *state) save() *Failure {
	if err := config.WriteConfigKeys(s.configPath(), config.KV{Key: "mcp_servers", Value: s.configured, Delete: len(s.configured.Keys) == 0}); err != nil {
		return failure(5024, "could not save MCP configuration")
	}
	return nil
}
