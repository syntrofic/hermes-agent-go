package mcp

import (
	"fmt"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// LoadMCPServersMap returns mcp_servers as *pyval.Map (empty map when absent).
func LoadMCPServersMap() (*pyval.Map, *pyval.Map, error) {
	user, err := config.Load(home.ConfigPath())
	if err != nil {
		return nil, nil, err
	}
	if user == nil {
		user = pyval.NewMap()
	}
	raw, ok := user.Get("mcp_servers")
	if !ok || raw == nil {
		return user, pyval.NewMap(), nil
	}
	m, ok := raw.(*pyval.Map)
	if !ok || m == nil {
		return user, pyval.NewMap(), nil
	}
	return user, m, nil
}

// ServerNames lists configured mcp_servers keys in insertion order.
func ServerNames(servers *pyval.Map) []string {
	if servers == nil {
		return nil
	}
	return append([]string(nil), servers.Keys...)
}

// LookupServer returns the named entry or (nil, false).
func LookupServer(servers *pyval.Map, name string) (*pyval.Map, bool) {
	if servers == nil {
		return nil, false
	}
	v, ok := servers.Get(name)
	if !ok || v == nil {
		return nil, false
	}
	m, ok := v.(*pyval.Map)
	return m, ok && m != nil
}

// ValidateOrWarnIssues mirrors _validate_or_warn for a proto server entry.
func ValidateOrWarnIssues(name string, entry *pyval.Map) []string {
	if entry == nil {
		return nil
	}
	var command any
	var args any
	env := map[string]string{}
	if v, ok := entry.Get("command"); ok {
		command = v
	}
	if v, ok := entry.Get("args"); ok {
		args = v
	}
	if v, ok := entry.Get("env"); ok {
		if em, ok := v.(*pyval.Map); ok {
			for _, k := range em.Keys {
				if ev, ok := em.Get(k); ok && ev != nil {
					env[k] = fmt.Sprint(ev)
				}
			}
		}
	}
	return ValidateServerEntry(name, command, args, env)
}

// SaveMCPServer writes mcp_servers.<name> via SaveConfig. False when validation fails.
func SaveMCPServer(name string, entry *pyval.Map) (bool, []string) {
	issues := ValidateOrWarnIssues(name, entry)
	if len(issues) > 0 {
		return false, issues
	}
	user, servers, err := LoadMCPServersMap()
	if err != nil {
		return false, []string{err.Error()}
	}
	servers.Set(name, entry)
	user.Set("mcp_servers", servers)
	if err := config.SaveConfig(home.ConfigPath(), user); err != nil {
		return false, []string{err.Error()}
	}
	return true, nil
}

// RemoveMCPServer deletes mcp_servers.<name>. True when it existed.
func RemoveMCPServer(name string) (bool, error) {
	user, servers, err := LoadMCPServersMap()
	if err != nil {
		return false, err
	}
	if _, ok := servers.Get(name); !ok {
		return false, nil
	}
	servers.Delete(name)
	if len(servers.Keys) == 0 {
		user.Delete("mcp_servers")
	} else {
		user.Set("mcp_servers", servers)
	}
	return true, config.SaveConfig(home.ConfigPath(), user)
}

// ServerFromEntry builds a Connect-ready Server from a config map entry.
func ServerFromEntry(name string, entry *pyval.Map) Server {
	return serverFromMap(name, entry)
}

// NewServerEntry builds a pyval map for a new mcp_servers entry.
func NewServerEntry(url, command string, args []string, env map[string]string, connectTimeout any, enabled any) *pyval.Map {
	m := pyval.NewMap()
	if url != "" {
		m.Set("url", url)
	} else {
		m.Set("command", command)
		if len(args) > 0 {
			aa := make([]any, len(args))
			for i, a := range args {
				aa[i] = a
			}
			m.Set("args", aa)
		}
		if len(env) > 0 {
			em := pyval.NewMap()
			for k, v := range env {
				em.Set(k, v)
			}
			m.Set("env", em)
		}
	}
	if connectTimeout != nil {
		m.Set("connect_timeout", connectTimeout)
	}
	if enabled != nil {
		m.Set("enabled", enabled)
	}
	return m
}

// SetToolsInclude sets tools.include (and clears exclude).
func SetToolsInclude(entry *pyval.Map, names []string) {
	tools := pyval.NewMap()
	aa := make([]any, len(names))
	for i, n := range names {
		aa[i] = n
	}
	tools.Set("include", aa)
	entry.Set("tools", tools)
}

// ClearTools removes the tools filter (all enabled).
func ClearTools(entry *pyval.Map) {
	entry.Delete("tools")
}

// DisplayHermesHome is the path shown in save messages (~/.hermes or absolute HERMES_HOME).
func DisplayHermesHome() string {
	return home.Display()
}
