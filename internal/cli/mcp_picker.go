package cli

import (
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/mcpadmin"
	"golang.org/x/term"
)

func runMcpPicker(c *Ctx, _ bool) int {
	fd := toolInputFD(c)
	for {
		rows, err := mcpBuildRows()
		if err != nil {
			fmt.Fprintf(c.Stderr, "Error: %v\n", err)
			return 1
		}
		if fd < 0 || len(rows) == 0 {
			mcpPrintRowsText(c.Stdout, rows)
			return 0
		}
		items := make([]string, len(rows))
		for i, r := range rows {
			items[i] = mcpFormatRow(r)
		}
		idx, ok := toolChoice(c, fd, "MCP Catalog  —  ↑↓ navigate  ENTER act on entry  ESC/q quit", items, 0)
		if !ok {
			return 0
		}
		if err := mcpPickAction(c, fd, rows[idx]); err != nil {
			mcpError(c.Stdout, safeToolLabel(err.Error()))
		}
	}
}
func mcpPickAction(c *Ctx, fd int, row mcpPickerRow) error {
	name, label := row.Name, safeToolLabel(row.Name)
	if row.Status == mcpStatusNotInstalled {
		return cliInstallMCP(c, fd, *row.Entry, "install")
	}
	custom := row.Entry == nil
	enabled := row.Status == mcpStatusEnabled || row.Status == mcpStatusCustomEnabled
	choice := 1
	if custom || enabled {
		title := "Action for '" + label + "'"
		items := []string{"Configure tools (probe server + re-pick)", "Disable (keep config, stop loading on next session)", "Uninstall (remove config and any cloned files)", "Reinstall (re-clone, re-prompt for credentials)"}
		if custom {
			title += " (custom)"
			items = items[:3]
			items[1] = "Disable"
			if !enabled {
				items[1] = "Enable"
			}
			items[2] = "Remove from config"
		} else {
			mcpInfo(c.Stdout, "'"+label+"' is already enabled.")
		}
		var ok bool
		choice, ok = toolChoice(c, fd, title, items, 0)
		if !ok {
			return nil
		}
	}
	switch choice {
	case 0:
		cfg, _, e := mcp.LoadMCPServersMap()
		if e != nil {
			return e
		}
		return toolMCPMenu(c, fd, cfg, name)
	case 1:
		p := mcpadmin.Scope{Home: home.Dir()}
		if _, e := p.Mutate("enabled", name, mcpadmin.FromMap(map[string]any{"enabled": !enabled})); e != nil {
			return e
		}
		status := "enabled"
		if enabled {
			status = "disabled"
		}
		mcpSuccess(c.Stdout, fmt.Sprintf("'%s' %s. Start a new Hermes session for changes to take effect.", label, status))
	case 2:
		if custom {
			if !mcpConfirm(c, "Remove '"+label+"' from mcp_servers?", false) {
				return nil
			}
			ok, e := mcp.RemoveMCPServer(name)
			if e != nil {
				return e
			}
			if ok {
				mcpSuccess(c.Stdout, "Removed '"+label+"'")
			}
		} else {
			if !mcpConfirm(c, "Uninstall '"+label+"'?", false) {
				return nil
			}
			ok, e := mcp.UninstallEntry(name, true)
			if e != nil {
				return e
			}
			if ok {
				mcpSuccess(c.Stdout, "Uninstalled '"+label+"'. Credentials in .env preserved — delete manually if no longer needed.")
			}
		}
	case 3:
		return cliInstallMCP(c, fd, *row.Entry, "reinstall")
	}
	return nil
}

func cliInstallMCP(c *Ctx, fd int, entry mcp.CatalogEntry, verb string) error {
	say := func(msg, kind string) {
		if kind == "blank" {
			fmt.Fprintln(c.Stdout)
			return
		}
		mcpSay(c.Stdout, msg)
	}
	prompts := mcp.CatalogPrompts{
		Credential: func(spec mcp.EnvVarSpec) (string, error) {
			label := safeToolLabel(spec.Prompt)
			if label == "" {
				label = spec.Name
			}
			if spec.Default != "" && !spec.Secret {
				label += " [" + safeToolLabel(spec.Default) + "]"
			}
			label = "  " + label + ": "
			value := ""
			if spec.Secret {
				fmt.Fprint(c.Stdout, label)
				data, e := term.ReadPassword(fd)
				fmt.Fprintln(c.Stdout)
				if e != nil {
					return "", fmt.Errorf("credential entry cancelled")
				}
				value = strings.TrimSpace(string(data))
			} else {
				var ok bool
				value, ok = skillPromptLine(c, label)
				if !ok {
					return "", fmt.Errorf("prompt cancelled")
				}
			}
			if value == "" {
				value = spec.Default
			}
			return value, nil
		},
		Select: func(name string, tools []mcp.Tool, checked []bool) bool {
			items := make([]skillConfigItem, len(tools))
			for i, t := range tools {
				desc := []rune(t.Description)
				if len(desc) > 60 {
					desc = append(desc[:60], '.', '.', '.')
				}
				items[i] = skillConfigItem{label: safeToolLabel(t.Name + "  —  " + string(desc))}
			}
			return skillChecklist(c, fd, "Select tools for '"+safeToolLabel(name)+"' (SPACE toggle, ENTER confirm)", items, checked)
		},
	}
	if err := mcp.InstallEntry(entry, true, nil, say, fd >= 0, prompts); err != nil {
		return fmt.Errorf("%s failed: %w", verb, err)
	}
	return nil
}
