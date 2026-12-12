package cli

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/toolsets"
)

func matchToolFilter(name string, patterns []string) bool {
	return mcp.MatchToolFilter(name, patterns)
}

// An empty include list must keep blocking all tools. Preserve exclusion
// globs when changing a literal so newly added tools still obey them.
func applyToolChecklist(c *Ctx, name string, tools *pyval.Map, all []mcp.Tool, selected []bool, exclude []string, included bool) {
	var names []any
	for i, t := range all {
		if selected[i] {
			names = append(names, t.Name)
		}
	}
	if !included && len(exclude) > 0 {
		literals := toolsets.Set{}
		var globs []string
		for _, pattern := range exclude {
			if strings.ContainsAny(pattern, "*?[") {
				globs = append(globs, pattern)
			} else {
				literals[pattern] = true
			}
		}
		slices.Sort(globs)
		shadowed := 0
		for i, t := range all {
			if selected[i] {
				delete(literals, t.Name)
				if matchToolFilter(t.Name, globs) {
					shadowed++
				}
			} else if !matchToolFilter(t.Name, exclude) {
				literals[t.Name] = true
			}
		}
		if shadowed > 0 {
			cliPrintWarning(c.Stdout, fmt.Sprintf("  %s: %d re-enabled tool(s) still match glob exclude pattern(s) and stay excluded — edit mcp_servers.%s.tools.exclude in config.yaml to enable them.", safeToolLabel(name), shadowed, safeToolLabel(name)))
		}
		var updated []any
		for _, s := range append(globs, literals.Sorted()...) {
			updated = append(updated, s)
		}
		tools.Delete("include")
		if len(updated) > 0 {
			tools.Set("exclude", updated)
		} else {
			tools.Delete("exclude")
		}
		return
	}
	tools.Delete("exclude")
	if len(names) == len(all) {
		tools.Delete("include")
	} else {
		if names == nil {
			names = []any{}
		}
		tools.Set("include", names)
	}
}

func toolMCPMenu(c *Ctx, fd int, cfg *pyval.Map, only ...string) error {
	servers, _ := cfg.M["mcp_servers"].(*pyval.Map)
	if servers == nil || len(servers.Keys) == 0 {
		cliPrintInfo(c.Stdout, "No MCP servers configured.")
		return nil
	}
	var enabled []string
	for _, name := range servers.Keys {
		if len(only) > 0 && only[0] != name {
			continue
		}
		if entry, ok := servers.M[name].(*pyval.Map); ok && (len(only) > 0 || mcp.ServerEnabled(mcp.ServerFromEntry(name, entry))) {
			enabled = append(enabled, name)
		}
	}
	if len(enabled) == 0 {
		cliPrintInfo(c.Stdout, "All MCP servers are disabled.")
		return nil
	}
	fmt.Fprintln(c.Stdout, "\n  Discovering tools from MCP servers...")
	cliPrintInfo(c.Stdout, fmt.Sprintf("Connecting to %d server(s): %s", len(enabled), safeToolLabel(strings.Join(enabled, ", "))))
	changed := false
	for _, name := range enabled {
		entry := servers.M[name].(*pyval.Map)
		server := mcp.ServerFromEntry(name, entry)
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		session, err := mcp.Connect(ctx, server, os.Getenv)
		if err != nil {
			cancel()
			cliPrintWarning(c.Stdout, "  Could not connect to '"+safeToolLabel(name)+"'")
			continue
		}
		tools := session.Tools
		session.Close()
		cancel()
		if len(tools) == 0 {
			cliPrintInfo(c.Stdout, "  "+safeToolLabel(name)+": no tools found")
			continue
		}
		include, exclude, included := mcp.ToolFilters(server)
		var rows []skillConfigItem
		var checked []bool
		for _, t := range tools {
			label := t.Name
			if t.Description != "" {
				desc := []rune(t.Description)
				if len(desc) > 70 {
					desc = append(desc[:70], '.', '.', '.')
				}
				label += "  (" + string(desc) + ")"
			}
			rows = append(rows, skillConfigItem{label: safeToolLabel(label)})
			checked = append(checked, (!included || matchToolFilter(t.Name, include)) && !matchToolFilter(t.Name, exclude))
		}
		before := slices.Clone(checked)
		if !skillChecklist(c, fd, fmt.Sprintf("MCP Server: %s  (%d tools)", safeToolLabel(name), len(rows)), rows, checked) || slices.Equal(checked, before) {
			cliPrintInfo(c.Stdout, "  "+safeToolLabel(name)+": no changes")
			continue
		}
		applyToolChecklist(c, name, toolSection(entry, "tools"), tools, checked, exclude, included)
		count := 0
		for _, v := range checked {
			if v {
				count++
			}
		}
		cliPrintSuccess(c.Stdout, fmt.Sprintf("  %s: %d enabled, %d disabled", safeToolLabel(name), count, len(tools)-count))
		changed = true
	}
	if changed {
		if err := config.SaveConfig(home.ConfigPath(), cfg); err != nil {
			return err
		}
		fmt.Fprintln(c.Stdout, "\n  ✓ MCP tool configuration saved")
	}
	return nil
}
