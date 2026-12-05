package cli

import (
	"fmt"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func init() {
	Register("kanban boards list", cmdKanbanBoardsList)
	// Official bare `hermes kanban boards` defaults boards_action to list.
	Register("kanban boards", cmdKanbanBoardsList)
	Register("kanban boards show", cmdKanbanBoardsShow)
	Register("kanban list", cmdKanbanList)
}

func cmdKanbanBoardsList(c *Ctx) int {
	opts := kanban.ListOpts{
		JSON: boolArg(c, "json"),
		All:  boolArg(c, "all"),
	}
	boards := kanban.ListBoards(opts)
	fmt.Fprint(c.Stdout, kanban.FormatList(boards, opts))
	return 0
}

func cmdKanbanBoardsShow(c *Ctx) int {
	b := kanban.ShowBoard("")
	fmt.Fprint(c.Stdout, kanban.FormatShow(b))
	return 0
}

func cmdKanbanList(c *Ctx) int {
	opts := kanban.ListTaskOpts{
		JSON:               boolArg(c, "json"),
		Mine:               boolArg(c, "mine"),
		Assignee:           strArg(c, "assignee"),
		Status:             strArg(c, "status"),
		Tenant:             strArg(c, "tenant"),
		Session:            strArg(c, "session"),
		Archived:           boolArg(c, "archived"),
		Sort:               strArg(c, "sort"),
		WorkflowTemplateID: strArg(c, "workflow_template_id"),
		CurrentStepKey:     strArg(c, "current_step_key"),
	}
	tasks, err := kanban.ListTasks(opts)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	fmt.Fprint(c.Stdout, kanban.FormatTaskList(tasks, opts))
	return 0
}
