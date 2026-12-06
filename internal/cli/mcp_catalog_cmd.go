package cli

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() {
	Register("mcp", cmdMcpBare)
	Register("mcp catalog", cmdMcpCatalog)
	Register("mcp picker", cmdMcpPicker)
	Register("mcp install", cmdMcpInstall)
}

const (
	mcpStatusNotInstalled   = "available"
	mcpStatusDisabled       = "installed (disabled)"
	mcpStatusEnabled        = "enabled"
	mcpStatusCustomEnabled  = "custom — enabled"
	mcpStatusCustomDisabled = "custom — disabled"
)

var mcpUsageLines = []string{
	"hermes mcp                                    Open the catalog picker (default)",
	"hermes mcp catalog                            List Nous-approved MCPs",
	"hermes mcp install <name>                     Install a catalog MCP",
	"hermes mcp add <name> --url <endpoint>        Add a custom MCP server",
	"hermes mcp add <name> --command <cmd>         Add a stdio server",
	"hermes mcp add <name> --preset <preset>       Add from a known preset",
	"hermes mcp remove <name>                      Remove a server",
	"hermes mcp list                               List configured servers",
	"hermes mcp test <name>                        Test connection",
	"hermes mcp configure <name>                   Toggle tools",
	"hermes mcp login <name>                       Re-authenticate OAuth",
	"hermes mcp reauth <name> | --all              Re-auth one or all OAuth servers",
}

type mcpPickerRow struct {
	Name        string
	Description string
	Status      string
	Entry       *mcp.CatalogEntry // nil = custom
}

func mcpSay(w io.Writer, msg string) { fmt.Fprintln(w, msg) }

func mcpBuildRows() ([]mcpPickerRow, error) {
	entries, err := mcp.ListCatalog()
	if err != nil {
		return nil, err
	}
	servers, err := mcp.InstalledServersMap()
	if err != nil {
		return nil, err
	}
	catalogNames := map[string]bool{}
	var rows []mcpPickerRow
	for i := range entries {
		e := entries[i]
		catalogNames[e.Name] = true
		cfg := servers[e.Name]
		var status string
		if cfg == nil {
			status = mcpStatusNotInstalled
		} else if mcp.ServerEnabled(mcp.ServerFromEntry(e.Name, cfg)) {
			status = mcpStatusEnabled
		} else {
			status = mcpStatusDisabled
		}
		ent := e
		rows = append(rows, mcpPickerRow{Name: e.Name, Description: e.Description, Status: status, Entry: &ent})
	}
	var custom []string
	for name := range servers {
		if !catalogNames[name] {
			custom = append(custom, name)
		}
	}
	sort.Strings(custom)
	for _, name := range custom {
		cfg := servers[name]
		status := mcpStatusCustomDisabled
		if mcp.ServerEnabled(mcp.ServerFromEntry(name, cfg)) {
			status = mcpStatusCustomEnabled
		}
		desc := "(no transport)"
		if v, ok := cfg.Get("url"); ok && v != nil && fmt.Sprint(v) != "" {
			desc = fmt.Sprint(v)
		} else if v, ok := cfg.Get("command"); ok && v != nil && fmt.Sprint(v) != "" {
			desc = fmt.Sprint(v)
		}
		rows = append(rows, mcpPickerRow{Name: name, Description: desc, Status: status})
	}
	return rows, nil
}

func mcpFormatRow(r mcpPickerRow) string {
	return fmt.Sprintf("%-18s %-24s %s", r.Name, r.Status, r.Description)
}

func mcpPrintRowsText(w io.Writer, rows []mcpPickerRow) {
	fmt.Fprintln(w)
	if len(rows) == 0 {
		mcpSay(w, "  No MCPs in the catalog or configured.")
		fmt.Fprintln(w)
		return
	}
	mcpSay(w, "  MCP Catalog + configured servers:")
	fmt.Fprintln(w)
	fmt.Fprintf(w, "  %-18s %-24s %s\n", "Name", "Status", "Description")
	fmt.Fprintf(w, "  %s %s %s\n", strings.Repeat("-", 18), strings.Repeat("-", 24), strings.Repeat("-", 11))
	for _, r := range rows {
		fmt.Fprintf(w, "  %s\n", mcpFormatRow(r))
	}
	fmt.Fprintln(w)
	mcpSay(w, "  Install: hermes mcp install <name>    Picker: hermes mcp")
	for _, d := range mcp.CatalogDiagnostics() {
		if d.Kind == "future_manifest" {
			fmt.Fprintln(w)
			mcpSay(w, fmt.Sprintf("  ⚠ '%s' requires a newer Hermes — run `hermes update` to install this entry.", d.Name))
			fmt.Fprintln(w)
		}
	}
	fmt.Fprintln(w)
}

func mcpPrintUsage(w io.Writer) {
	fmt.Fprintln(w, "  Commands:")
	for _, line := range mcpUsageLines {
		mcpSay(w, "  "+line)
	}
	fmt.Fprintln(w)
}

func cmdMcpCatalog(c *Ctx) int {
	rows, err := mcpBuildRows()
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	mcpPrintRowsText(c.Stdout, rows)
	return 0
}

func cmdMcpPicker(c *Ctx) int {
	return runMcpPicker(c, false)
}

func cmdMcpBare(c *Ctx) int {
	code := runMcpPicker(c, false)
	mcpPrintUsage(c.Stdout)
	return code
}

func runMcpPicker(c *Ctx, _ bool) int {
	rows, err := mcpBuildRows()
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	// Interactive curses UI not ported: non-TTY and TTY both degrade to the text dump
	// (official non-TTY path). Matches plugins bare-toggle pattern for missing curses.
	mcpPrintRowsText(c.Stdout, rows)
	return 0
}

func cmdMcpInstall(c *Ctx) int {
	id := strArg(c, "identifier")
	entry, err := mcp.GetCatalogEntry(id)
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	if entry == nil {
		mcpSay(c.Stdout, fmt.Sprintf("  ✗ '%s' is not in the catalog. Run `hermes mcp catalog` to see available entries.", id))
		return 1
	}
	tty := false
	if f, ok := c.Stdin.(*os.File); ok {
		tty = isTTY(f)
	}
	say := func(msg, kind string) {
		if kind == "blank" {
			fmt.Fprintln(c.Stdout)
			return
		}
		mcpSay(c.Stdout, msg)
	}
	if err := mcp.InstallEntry(*entry, true, nil, say, tty); err != nil {
		mcpSay(c.Stdout, fmt.Sprintf("  ✗ install failed: %v", err))
		return 1
	}
	return 0
}

// silence unused import if pyval not needed — keep for future configure hooks
var _ = pyval.NewMap
