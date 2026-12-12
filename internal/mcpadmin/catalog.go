package mcpadmin

import (
	"fmt"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func stringArray(v []string) []any {
	out := make([]any, len(v))
	for i, s := range v {
		out[i] = s
	}
	return out
}

// v0.23.6's TUI uses str(transport) since TransportSpec has type but no kind.
// Keep the Python representation here and the typed field in the HTTP API.
func transportRepr(t mcp.TransportSpec) string {
	env := pyval.NewMap()
	keys := make([]string, 0, len(t.Env))
	for k := range t.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		env.Set(k, t.Env[k])
	}
	return fmt.Sprintf("TransportSpec(type=%s, command=%s, args=%s, url=%s, version=%s, env=%s)", pyval.Repr(t.Type), pyval.Repr(optional(t.Command)), pyval.Repr(stringArray(t.Args)), pyval.Repr(optional(t.URL)), pyval.Repr(optional(t.Version)), pyval.Repr(env))
}

func (p Scope) Catalog() (Response, *Failure) {
	st, err := p.load()
	if err != nil {
		return nil, err
	}
	entries, e := mcp.ListCatalog()
	if e != nil {
		return nil, failure(5024, "Catalog unavailable")
	}
	rows := make([]Response, 0, len(entries))
	for _, item := range entries {
		cfg, installed := mcp.LookupServer(st.configured, item.Name)
		enabled := installed && mcp.ServerEnabled(mcp.ServerFromEntry(item.Name, cfg))
		row := Response{"name": item.Name, "description": item.Description, "connector_slug": optional(item.ConnectorSlug), "installed": installed, "enabled": enabled}
		rows = append(rows, row)
		t := item.Transport
		if !p.Dashboard {
			row["requires"] = []string{}
			row["transport"] = transportRepr(t)
			continue
		}
		required := []Response{}
		for _, v := range item.Auth.Env {
			required = append(required, Response{"name": v.Name, "prompt": v.Prompt, "required": v.Required})
		}
		row["source"], row["transport"], row["auth_type"], row["required_env"] = item.Source, t.Type, item.Auth.Type, required
		row["command"], row["args"], row["url"] = optional(t.Command), stringArray(t.Args), optional(t.URL)
		row["needs_install"], row["post_install"], row["suggest"] = item.Install != nil, item.PostInstall, nil
		row["install_url"], row["install_ref"], row["bootstrap"] = nil, nil, []string{}
		row["default_enabled"] = nil
		if item.Tools.HasEnabled {
			row["default_enabled"] = stringArray(item.Tools.DefaultEnabled)
		}
		if v := item.Install; v != nil {
			row["install_url"], row["install_ref"], row["bootstrap"] = v.URL, optional(v.Ref), stringArray(v.Bootstrap)
		}
		if v := item.Suggest; v != nil {
			row["suggest"] = Response{"keywords": stringArray(v.Keywords), "hosts": stringArray(v.Hosts), "applications": stringArray(v.Applications), "examples": stringArray(v.Examples), "requires_app": v.RequiresApp}
		}
	}
	if !p.Dashboard {
		return Response{"servers": rows}, nil
	}
	diagnostics := []Response{}
	for _, d := range mcp.CatalogDiagnostics() {
		diagnostics = append(diagnostics, Response{"name": d.Name, "kind": d.Kind, "message": d.Message})
	}
	return Response{"entries": rows, "diagnostics": diagnostics}, nil
}

// Install writes all non-bootstrap entries in one profile-local transaction.
// Git bootstrap uses the dashboard's existing, separately tracked CLI worker.
func (p Scope) Install(body *pyval.Map, launch func(string) (string, error)) (Response, *Failure) {
	if !p.Allowed() {
		return nil, failure(4001, "MCP is disabled in safe mode")
	}
	name := txt(body.M["name"])
	item, e := mcp.GetCatalogEntry(name)
	if e != nil || item == nil {
		return nil, failure(4064, "No catalog entry '"+name+"'")
	}
	name = item.Name
	supplied := obj(body.M["env"])
	specs := map[string]mcp.EnvVarSpec{}
	for _, v := range item.Auth.Env {
		specs[v.Name] = v
	}
	unknown := []string{}
	for _, k := range supplied.Keys {
		if _, ok := specs[k]; !ok {
			unknown = append(unknown, k)
		}
		if _, ok := supplied.M[k].(string); !ok {
			return nil, failure(4001, "environment variables must contain strings")
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return nil, failure(4001, fmt.Sprintf("Catalog entry '%s' does not declare environment variable(s): %s", name, strings.Join(unknown, ", ")))
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	st, err := p.load()
	if err != nil {
		return nil, err
	}
	previous, err := st.entry(name, true)
	if err != nil && err.RPC == 4090 {
		return nil, err
	}
	env := p.env()
	secrets := map[string]string{}
	for _, spec := range item.Auth.Env {
		if e := config.ValidateEnvName(spec.Name); e != nil {
			return nil, failure(4001, e.Error())
		}
		val := txt(supplied.M[spec.Name])
		if val == "" {
			val = env(spec.Name)
		}
		if val == "" {
			val = spec.Default
		}
		if val == "" && spec.Required {
			return nil, failure(4001, "Missing required environment variable: "+spec.Name)
		}
		if spec.Secret && val != "" && txt(supplied.M[spec.Name]) != "" {
			secrets[spec.Name] = val
		}
	}
	var entry *pyval.Map
	if item.Install == nil {
		entry, e = mcp.BuildServerConfig(*item, "")
		if e != nil {
			return nil, failure(4001, e.Error())
		}
		for _, spec := range item.Auth.Env {
			if spec.Secret {
				continue
			}
			value := txt(supplied.M[spec.Name])
			if value == "" {
				value = env(spec.Name)
			}
			if value == "" {
				value = spec.Default
			}
			if value != "" {
				mcp.InlineNonSecret(entry, spec.Name, value)
			}
		}
		entry.Set("enabled", mcp.ParseBoolish(body.M["enable"], true))
		tools := pyval.NewMap()
		if previous != nil {
			tools = obj(previous.M["tools"])
		}
		if tools.M["include"] == nil && tools.M["exclude"] == nil {
			if item.Tools.HasExcluded {
				tools.Set("exclude", stringArray(item.Tools.DefaultExcluded))
			} else if item.Tools.HasEnabled {
				tools.Set("include", stringArray(item.Tools.DefaultEnabled))
			}
		}
		if len(tools.Keys) > 0 {
			entry.Set("tools", tools)
		}
		if err := validateEntry(name, entry); err != nil {
			return nil, err
		}
	}
	for key, value := range secrets {
		if err := p.saveSecret(key, value); err != nil {
			return nil, err
		}
	}
	out := Response{"ok": true, "name": name, "background": item.Install != nil}
	if item.Install != nil {
		if launch == nil {
			return nil, failure(4001, "MCP bootstrap requires a local operator")
		}
		action, e := launch(name)
		if e != nil {
			return nil, &Failure{5024, 500, "Install failed: could not launch MCP worker"}
		}
		out["action"] = action
		return out, nil
	}
	st.configured.Set(name, entry)
	return out, st.save()
}
