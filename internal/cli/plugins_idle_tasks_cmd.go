package cli

import (
	"fmt"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func init() {
	Register("plugins idle-tasks", cmdPluginsIdleTasks)
}

func cmdPluginsIdleTasks(c *Ctx) int {
	plugin := strArg(c, "name")
	pause := optStr(c, "pause")
	resume := optStr(c, "resume")
	h := home.Dir()

	var target *string
	paused := false
	if pause != nil {
		target = pause
		paused = true
	} else if resume != nil {
		target = resume
		paused = false
	}

	if target != nil {
		if plugin == "" {
			fmt.Fprintln(c.Stderr, plugins.IdleTasksPauseNeedsPlugin())
			return 1
		}
		var hit string
		for _, e := range plugins.IterIdleStateFiles(h, plugin) {
			task, _ := e.State["task"].(string)
			if task == *target {
				hit = e.Path
				break
			}
		}
		if hit == "" {
			fmt.Fprintln(c.Stderr, plugins.IdleTasksNotFound(*target, plugin))
			return 1
		}
		if _, err := plugins.SetIdlePaused(hit, paused); err != nil {
			fmt.Fprintln(c.Stderr, err.Error())
			return 1
		}
		fmt.Fprintln(c.Stdout, plugins.IdleTasksPausedResumed(plugin, *target, paused))
		return 0
	}

	fmt.Fprint(c.Stdout, plugins.FormatIdleTasksList(plugins.IterIdleStateFiles(h, plugin)))
	return 0
}
