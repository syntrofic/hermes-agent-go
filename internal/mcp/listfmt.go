package mcp

import (
	"fmt"
	"strings"
)

const (
	listEmpty = "" +
		"\n" +
		"  No MCP servers configured.\n" +
		"\n" +
		"  Add one with:\n" +
		"    hermes mcp add <name> --url <endpoint>\n" +
		"    hermes mcp add <name> --command <cmd> --args <args...>\n" +
		"\n"
)

// FormatList is official cmd_mcp_list typography (no ANSI; scriptable path).
func FormatList(servers []Server) string {
	if len(servers) == 0 {
		return listEmpty
	}
	var b strings.Builder
	b.WriteString("\n  MCP Servers:\n\n")
	fmt.Fprintf(&b, "  %-16s %-30s %-12s %-10s\n", "Name", "Transport", "Tools", "Status")
	b.WriteString("  " + strings.Repeat("─", 16) + " " + strings.Repeat("─", 30) + " " +
		strings.Repeat("─", 12) + " " + strings.Repeat("─", 10) + "\n")
	for _, s := range servers {
		transport := listTransport(s)
		if len(transport) > 28 {
			transport = transport[:25] + "..."
		}
		include, exclude, includePresent := ToolFilters(s)
		toolsStr := "all"
		if includePresent {
			toolsStr = fmt.Sprintf("%d selected", len(include))
		} else if len(exclude) > 0 {
			toolsStr = fmt.Sprintf("-%d excluded", len(exclude))
		}
		enabled := ServerEnabled(s)
		status := "✓ enabled"
		if !enabled {
			status = "✗ disabled"
			withoutLegacy := s
			withoutLegacy.Disabled = nil
			if ServerEnabled(withoutLegacy) {
				escaped := strings.ReplaceAll(s.Name, ".", `\.`)
				status += fmt.Sprintf(" (legacy `disabled` key; `hermes config set mcp_servers.%s.enabled true` clears it)", escaped)
			}
		}
		fmt.Fprintf(&b, "  %-16s %-30s %-12s %s\n", s.Name, transport, toolsStr, status)
	}
	b.WriteByte('\n')
	return b.String()
}

func listTransport(s Server) string {
	if s.HasURL {
		return s.URL
	}
	if s.Command != "" {
		transport := s.Command
		if len(s.Args) > 0 {
			n := len(s.Args)
			if n > 2 {
				n = 2
			}
			parts := make([]string, n)
			for i := 0; i < n; i++ {
				parts[i] = s.Args[i]
			}
			transport = transport + " " + strings.Join(parts, " ")
		}
		return transport
	}
	return "?"
}
