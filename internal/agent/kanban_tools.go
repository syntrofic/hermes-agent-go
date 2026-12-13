package agent

import (
	"os"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/toolsets"
)

// A profile can expose the board to an orchestrator without making its chat
// a dispatcher-owned run. The scheduled and delegated paths supply their own
// narrower lists and never use this helper.
func oneshotToolNames(request string) []string {
	return oneshotToolNamesWithDesktop(request, false)
}

func oneshotToolNamesWithDesktop(request string, desktop bool) []string {
	var requested []string
	if request != "" {
		requested = toolsets.ParseConfigStringList(request)
	}
	cfg, _ := config.Load(home.ConfigPath())
	if cfg == nil {
		cfg = pyval.NewMap()
	}
	source := "cli"
	if desktop {
		source = "desktop"
	}
	names, _ := toolsets.NewView(cfg).SelectToolNames(cfg, source, requested, cfg.M)
	return applyKanbanWorkerSelection(names, cfg)
}

func agentToolNames(opts OneshotOpts, cfg *pyval.Map) ([]string, []string) {
	source := opts.Source
	if source == "" {
		source = "cli"
	}
	names, _ := toolsets.NewView(cfg).SelectToolNames(cfg, source, opts.SelectedToolsets, cfg.M)
	return applyKanbanWorkerSelection(names, cfg), nil
}

func viewSelection(cfg *pyval.Map, source string, requested []string) []string {
	if source == "" {
		source = "cli"
	}
	_, selection := toolsets.NewView(cfg).SelectToolNames(cfg, source, requested, cfg.M)
	return selection
}

func applyKanbanWorkerSelection(names []string, cfg *pyval.Map) []string {
	if os.Getenv("HERMES_DELEGATED_CHILD_CONTEXT") != "" {
		return names
	}
	worker := strings.TrimSpace(os.Getenv("HERMES_KANBAN_TASK")) != ""
	if worker {
		set := map[string]bool{}
		for _, name := range names {
			if name == "kanban_list" || name == "kanban_unblock" {
				continue
			}
			set[name] = true
		}
		for name := range toolsets.NewView(cfg).Resolve("kanban") {
			if name == "kanban_list" || name == "kanban_unblock" {
				continue
			}
			set[name] = true
		}
		if agent, ok := cfg.M["agent"].(*pyval.Map); ok {
			toolsets.NewView(cfg).ApplySelection(set, toolsets.ParseConfigStringList(agent.M["disabled_toolsets"]), true)
		}
		out := make([]string, 0, len(set))
		for name := range set {
			out = append(out, name)
		}
		sort.Strings(out)
		return out
	}
	return names
}

func desktopToolEnabled(config map[string]any, name string) bool {
	return toolsets.DesktopToolEnabled(config, name)
}
