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
