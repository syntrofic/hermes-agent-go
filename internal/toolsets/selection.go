package toolsets

import (
	"os"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// ToolSelection is a resolved toolset selection. Empty distinguishes an
// explicitly saved zero-tool state from All, which selects every toolset.
type ToolSelection struct {
	Names []string
	All   bool
}

// SurfaceToolsetNames ports CLIENT_SURFACE_TOOLSETS for one session source.
func SurfaceToolsetNames(source string) []string {
	names := []string{"project"}
	if source == "desktop" {
		names = append(names, "desktop_ui", "catalog")
	}
	return names
}

// ResolveSelection ports tui_gateway.agent_factory._load_enabled_toolsets.
// requested, when non-nil, is a typed per-session policy. A nil policy uses
// HERMES_TUI_TOOLSETS and then the profile's configured CLI selection. The
// surface fold-in happens before disabled_toolsets is applied.
func (v *View) ResolveSelection(cfg *pyval.Map, source string, requested []string) ToolSelection {
	explicit := requested
	if explicit == nil {
		if raw := os.Getenv("HERMES_TUI_TOOLSETS"); strings.TrimSpace(raw) != "" {
			explicit = strings.Split(raw, ",")
			for i := range explicit {
				explicit[i] = strings.TrimSpace(explicit[i])
			}
		}
	}
	selection := ToolSelection{}
	if explicit != nil {
		if len(explicit) == 0 {
			return ToolSelection{Names: []string{}}
		}
		names, valid := v.resolveExplicitSelection(cfg, explicit)
		if valid {
			// An operator or session pin replaces the configured selection and
			// its surface fold-in. Disabled toolsets are still subtracted last.
			selection.Names, selection.All = names, false
			if names == nil {
				selection.All = true
			}
			return selection
		}
	}
	enabled := v.PlatformTools(cfg, "cli", true)
	if len(enabled) > 0 {
		disabled := v.disabledToolsetNames(cfg)
		fold := Set{}
		for _, name := range SurfaceToolsetNames(source) {
			if name == "desktop_ui" || !nameInSet(disabled, name) {
				fold[name] = true
			}
		}
		selection.Names = fold.minus(enabled).Sorted()
		selection.Names = append(selection.Names, enabled.Sorted()...)
		sort.Strings(selection.Names)
		return selection
	}
	if platformSelectionExplicit(cfg, "cli") {
		return ToolSelection{Names: []string{}}
	}
	return ToolSelection{All: true}
}

// SelectToolNames resolves enabled and disabled toolsets into registered local
// tool names. catalog is represented by its schema so the gateway's catalog
// listing matches upstream; execution still rejects the unported tool.
func (v *View) SelectToolNames(cfg *pyval.Map, source string, requested []string, display map[string]any) ([]string, []string) {
	selection := v.ResolveSelection(cfg, source, requested)
	tools := Set{}
	if selection.All {
		tools = v.Resolve("all")
	} else {
		v.ApplySelection(tools, selection.Names, false)
	}
	v.ApplySelection(tools, v.disabledToolsetNames(cfg), true)
	desktopUI := false
	for _, toolset := range selection.Names {
		if toolset == "desktop_ui" {
			desktopUI = true
			break
		}
	}
	if desktopUI {
		for name := range v.Resolve("desktop_ui") {
			tools[name] = true
		}
	}
	names := make([]string, 0, len(tools))
	for _, name := range tools.Sorted() {
		if !v.localToolAvailable(name) || name == "setup_beat" {
			continue
		}
		if source == "desktop" && !DesktopToolEnabled(display, name) {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, selectionNames(selection)
}

func (v *View) resolveExplicitSelection(cfg *pyval.Map, requested []string) ([]string, bool) {
	names := []string{}
	unresolved := []string{}
	for _, raw := range requested {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if v.Validate(name) {
			if name == "all" || name == "*" {
				return nil, true
			}
			if !nameInSet(names, name) {
				names = append(names, name)
			}
			continue
		}
		unresolved = append(unresolved, name)
	}
	servers := map[string]bool{}
	for _, server := range mcp.ServersFromUserConfig(cfg) {
		if mcp.ServerEnabled(server) {
			servers[server.Name] = true
		}
	}
	for _, name := range unresolved {
		if servers[name] && !nameInSet(names, name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil, false
	}
	sort.Strings(names)
	return names, true
}

func (v *View) disabledToolsetNames(cfg *pyval.Map) []string {
	agent, _ := cfg.M["agent"].(*pyval.Map)
	if agent == nil {
		return nil
	}
	names := []string{}
	for _, name := range ParseConfigStringList(agent.M["disabled_toolsets"]) {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}
	return names
}

func platformSelectionExplicit(cfg *pyval.Map, platform string) bool {
	pt, _ := cfg.M["platform_toolsets"].(*pyval.Map)
	if pt == nil {
		return false
	}
	_, explicit := ParsePlatformToolsetsValue(pt.M[platform])
	return explicit
}

func selectionNames(selection ToolSelection) []string {
	if selection.All {
		return nil
	}
	return append([]string{}, selection.Names...)
}

func nameInSet(names []string, name string) bool {
	for _, candidate := range names {
		if candidate == name {
			return true
		}
	}
	return false
}

// DesktopToolEnabled mirrors display flags checked by the desktop bridge.
func DesktopToolEnabled(display map[string]any, name string) bool {
	if section, ok := display["display"].(*pyval.Map); ok {
		display = section.M
	}
	switch name {
	case "gui_tour":
		value, ok := display["in_app_tours"]
		return !ok || Truthy(value)
	case "show_tip":
		value, ok := display["in_app_tips"]
		return !ok || Truthy(value)
	case "react_to_message":
		value, ok := display["message_reactions"]
		return ok && Truthy(value)
	default:
		return true
	}
}

// Truthy accepts the bool-like values used by display configuration.
func Truthy(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "yes", "on":
			return true
		}
	case int:
		return v != 0
	case int64:
		return v != 0
	case float64:
		return v != 0
	}
	return false
}
