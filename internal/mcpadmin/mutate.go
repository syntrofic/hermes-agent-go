package mcpadmin

import (
	"fmt"
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func bearer(value string) string {
	v := strings.TrimSpace(value)
	if len(v) > 7 && strings.EqualFold(v[:7], "Bearer ") {
		v = strings.TrimSpace(v[7:])
	}
	if strings.EqualFold(v, "bearer") || strings.ContainsAny(v, "\x00\r\n") {
		return ""
	}
	return v
}
func (p Scope) saveSecret(name, secret string) *Failure {
	if err := config.ValidateEnvName(name); err != nil {
		return failure(5024, err.Error())
	}
	if strings.ContainsAny(secret, "\x00\r\n") {
		return failure(4063, "value is not a valid credential")
	}
	if os.MkdirAll(p.Home, 0700) != nil || !fileOK(p.envPath()) || dotenv.Save(p.envPath(), name, secret) != nil || os.Chmod(p.envPath(), 0600) != nil {
		return failure(5024, "failed to save credential")
	}
	return nil
}
func httpEntry(body *pyval.Map) (*pyval.Map, *Failure) {
	fail := func(msg string) (*pyval.Map, *Failure) { return nil, failure(4001, msg) }
	u, c, auth := txt(body.M["url"]), txt(body.M["command"]), strings.ToLower(txt(body.M["auth"]))
	if auth == "" {
		auth = "none"
	}
	if (u == "") == (c == "") {
		return fail("Provide exactly one of URL (HTTP/SSE) or command (stdio)")
	}
	if auth != "none" && auth != "header" && auth != "oauth" {
		return fail("Unsupported auth mode: " + auth)
	}
	x := pyval.NewMap()
	args, ok := body.M["args"].([]any)
	if !ok && body.M["args"] != nil {
		return fail("Arguments must be an array")
	}
	env, ok := body.M["env"].(*pyval.Map)
	if !ok && body.M["env"] != nil {
		return fail("Environment must be a mapping")
	}
	env = obj(env)
	if u != "" {
		if len(args) > 0 {
			return fail("Arguments are only supported for stdio MCP servers")
		}
		if len(env.Keys) > 0 {
			return fail("Environment variables are only supported for stdio MCP servers")
		}
		if auth == "header" {
			if bearer(txt(body.M["bearer_token"])) == "" {
				return fail("Bearer token is required")
			}
		} else if body.M["bearer_token"] != nil {
			return fail("Bearer token requires header authentication")
		}
		x.Set("url", u)
		if auth == "oauth" {
			x.Set("auth", "oauth")
		}
	} else {
		if auth != "none" || body.M["bearer_token"] != nil {
			return fail("HTTP authentication is not supported for stdio MCP servers")
		}
		x.Set("command", c)
		if len(args) > 0 {
			x.Set("args", args)
		}
		if len(env.Keys) > 0 {
			x.Set("env", env)
		}
	}
	return x, nil
}
func rpcEntry(body *pyval.Map) (*pyval.Map, *Failure) {
	preset := txt(body.M["preset"])
	x := obj(body.M["config"])
	if txt(x.M["url"]) != "" || txt(x.M["command"]) != "" {
		return x, nil
	}
	if preset == "" {
		return nil, failure(4063, "config must specify a 'url' (http) or 'command' (stdio), or a valid 'preset'")
	}
	e, err := mcp.GetCatalogEntry(preset)
	if err != nil {
		return nil, failure(5024, "could not read MCP catalog")
	}
	if e == nil {
		if preset != "codex" {
			return nil, failure(4063, "Unknown MCP catalog entry or preset: "+preset)
		}
		x.Set("command", "codex")
		x.Set("args", []any{"mcp-server"})
		return x, nil
	}
	defaults, err := mcp.BuildServerConfig(*e, "")
	if err != nil {
		return nil, failure(5024, err.Error())
	}
	for _, k := range defaults.Keys {
		if _, ok := x.Get(k); !ok {
			x.Set(k, defaults.M[k])
		}
	}
	return x, nil
}
func validateEntry(name string, x *pyval.Map) *Failure {
	if txt(name) == "" || strings.ContainsAny(name, "\r\n\x00") {
		return failure(4063, "Server name is required")
	}
	if x == nil {
		return failure(4001, fmt.Sprintf("Server '%s': expected an object", name))
	}
	for _, key := range []string{"url", "command"} {
		if v := x.M[key]; v != nil {
			if _, ok := v.(string); !ok {
				return failure(4001, key+" must be a string")
			}
		}
	}
	if v := x.M["args"]; v != nil {
		args, ok := v.([]any)
		if !ok {
			return failure(4001, "args must be an array")
		}
		for _, arg := range args {
			if _, ok := arg.(string); !ok {
				return failure(4001, "args must contain strings")
			}
		}
	}
	for _, key := range []string{"env", "headers"} {
		if x.M[key] == nil {
			continue
		}
		m, ok := x.M[key].(*pyval.Map)
		if !ok {
			return failure(4001, key+" must be a mapping")
		}
		for k, v := range m.M {
			str, ok := v.(string)
			if !ok || strings.ContainsAny(str, "\x00\r\n") || strings.ContainsAny(k, "\x00\r\n=") {
				return failure(4001, "invalid "+key+" entry")
			}
			if key == "env" {
				if err := config.ValidateEnvName(k); err != nil {
					return failure(4001, err.Error())
				}
			}
		}
	}
	if len(mcp.ValidateOrWarnIssues(name, x)) > 0 {
		return failure(4001, fmt.Sprintf("server '%s' rejected: suspicious command/args configuration", name))
	}
	return nil
}
func headerRef(x *pyval.Map, key string) {
	h := pyval.NewMap()
	h.Set("Authorization", "Bearer $"+"{"+key+"}")
	x.Set("headers", h)
}
func (p Scope) Mutate(op, name string, body *pyval.Map) (Response, *Failure) {
	if !p.Allowed() {
		return nil, failure(4001, "MCP is disabled in safe mode")
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	st, err := p.load()
	if err != nil {
		return nil, err
	}
	if op == "replace" {
		servers, ok := body.M["servers"].(*pyval.Map)
		if !ok {
			return nil, failure(4001, "servers must be a mapping")
		}
		owners := plugins.PortableMCPOwners(p.Home)
		for _, n := range servers.Keys {
			if owner := owners[n]; owner != "" {
				return nil, failure(4001, fmt.Sprintf("Server '%s' is provided by plugin '%s' and cannot be modified", n, owner))
			}
			entry, _ := mcp.LookupServer(servers, n)
			if err := validateEntry(n, entry); err != nil {
				return nil, err
			}
		}
		st.configured = servers
		return Response{"ok": true}, st.save()
	}
	if name == "" {
		return nil, failure(4063, "Server name is required")
	}
	x, found := st.entry(name, true)
	if found != nil && found.RPC == 4090 {
		return nil, found
	}
	if op != "add" && found != nil {
		return nil, found
	}
	out := Response{"ok": true, "name": name}
	var key, value string
	switch op {
	case "remove":
		st.configured.Delete(name)
		delete(out, "name")
		if !p.Dashboard {
			out["removed"] = true
		}
		return out, st.save()
	case "enabled":
		enabled, ok := body.M["enabled"].(bool)
		if !ok {
			return nil, failure(4001, "enabled must be boolean")
		}
		x.Set("enabled", enabled)
		x.Delete("disabled")
		out["enabled"] = enabled
		return out, st.save()
	case "add":
		if found == nil {
			label := "server"
			if p.Dashboard {
				label = "Server"
			}
			return nil, failure(4090, fmt.Sprintf("%s '%s' already exists", label, name))
		}
		if p.Dashboard {
			x, err = httpEntry(body)
		} else {
			x, err = rpcEntry(body)
		}
		if err != nil {
			return nil, err
		}
		if token := txt(body.M["bearer_token"]); token != "" {
			key, value = mcp.EnvKeyForServer(name), bearer(token)
			if value == "" {
				return nil, failure(5024, "Bearer token is required")
			}
			headerRef(x, key)
		}
	case "set_api_key":
		key = txt(body.M["env_var"])
		if key == "" {
			key = mcp.EnvKeyForServer(name)
		}
		value, _ = body.M["value"].(string)
		if txt(x.M["url"]) != "" {
			value = bearer(value)
			headerRef(x, key)
		} else {
			env := obj(x.M["env"])
			env.Set(key, "$"+"{"+key+"}")
			x.Set("env", env)
		}
		if txt(value) == "" {
			return nil, failure(4063, "value is not a valid credential")
		}
		out["env_var"] = key
	default:
		return nil, failure(4001, "unknown MCP operation")
	}
	if err = validateEntry(name, x); err != nil {
		return nil, err
	}
	if key != "" {
		if err = p.saveSecret(key, value); err != nil {
			return nil, err
		}
	}
	st.configured.Set(name, x)
	if err = st.save(); err != nil {
		return nil, err
	}
	row := st.summary(name, x, false)
	if p.Dashboard {
		return row, nil
	}
	out["server"] = row
	return out, nil
}
