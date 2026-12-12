package agent

import (
	"os"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
	"github.com/syntrofic/hermes-agent-go/internal/toolsets"
)

// A profile can expose the board to an orchestrator without making its chat
// a dispatcher-owned run. The scheduled and delegated paths supply their own
// narrower lists and never use this helper.
func oneshotToolNames(request string) []string {
	names := mcp.ParseToolsets(request)
	explicitBoard := nameIn("kanban", names)
	explicit := explicitBoard || nameIn("project", names)
	worker := strings.TrimSpace(os.Getenv("HERMES_KANBAN_TASK")) != ""
	if os.Getenv("HERMES_DELEGATED_CHILD_CONTEXT") != "" {
		return tools.DefaultOneshotNames
	}
	cfg, _ := config.Load(home.ConfigPath())
	if cfg == nil {
		cfg = pyval.NewMap()
	}
	view := toolsets.NewView(cfg)
	enabled := explicitBoard || worker
	project := nameIn("project", names)
	if len(names) == 0 {
		listed, _ := toolsets.ParsePlatformToolsetsValue(cfg.M["toolsets"])
		platform := view.PlatformTools(cfg, "cli", false)
		enabled = enabled || nameIn("kanban", listed) || platform["kanban"]
		project = nameIn("project", listed) || platform["project"]
	}
	if agent, ok := cfg.M["agent"].(*pyval.Map); ok {
		disabled, _ := toolsets.ParsePlatformToolsetsValue(agent.M["disabled_toolsets"])
		if nameIn("project", disabled) {
			project = false
		}
		if nameIn("kanban", disabled) {
			enabled = false
		}
	}
	if !enabled && !explicit && !project {
		return tools.DefaultOneshotNames
	}
	set := toolsets.Set{}
	if !explicit {
		for _, n := range tools.DefaultOneshotNames {
			set[n] = true
		}
	} else {
		for _, ts := range names {
			if ts == "kanban" || ts == "project" {
				continue
			}
			for n := range view.Resolve(ts) {
				set[n] = true
			}
		}
	}
	if enabled {
		for n := range view.Resolve("kanban") {
			if worker && (n == "kanban_list" || n == "kanban_unblock") {
				continue
			}
			set[n] = true
		}
	}
	if project {
		set["desktop_project"] = true
	} else {
		delete(set, "desktop_project")
	}
	result := []string{}
	for _, n := range tools.Names() {
		if set[n] {
			result = append(result, n)
		}
	}
	sort.Strings(result)
	return result
}
