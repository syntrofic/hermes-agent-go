package cli

import (
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func init() {
	Register("kanban boards list", cmdKanbanBoardsList)
	// Official bare `hermes kanban boards` defaults boards_action to list.
	Register("kanban boards", cmdKanbanBoardsList)
	Register("kanban boards show", cmdKanbanBoardsShow)
	Register("kanban list", cmdKanbanList)
	Register("kanban show", cmdKanbanShow)
	Register("kanban diagnostics", cmdKanbanDiagnostics)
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

func cmdKanbanShow(c *Ctx) int {
	id := strArg(c, "task_id")
	opts := kanban.ShowTaskOpts{
		JSON:      boolArg(c, "json"),
		StateType: strArg(c, "state_type"),
		StateName: strArg(c, "state_name"),
	}
	if msg := kanban.ValidateRunState(opts.StateType, opts.StateName); msg != "" {
		fmt.Fprintln(c.Stderr, msg)
		return 2
	}
	s, ok := kanban.GetTaskShow(id, opts)
	if !ok {
		fmt.Fprint(c.Stderr, kanban.FormatTaskShowNotFound(id))
		return 1
	}
	if opts.JSON {
		fmt.Fprint(c.Stdout, kanban.FormatTaskShowJSON(*s))
		return 0
	}
	fmt.Fprint(c.Stdout, kanban.FormatTaskShow(*s))
	return 0
}

func cmdKanbanDiagnostics(c *Ctx) int {
	opts := kanban.DiagOpts{
		JSON:     boolArg(c, "json"),
		Severity: strArg(c, "severity"),
		TaskID:   strArg(c, "task"),
	}
	diags, meta, err := kanban.ListDiagnostics(opts)
	if err != nil {
		if strings.HasPrefix(err.Error(), "no such task:") {
			fmt.Fprintln(c.Stderr, err.Error())
			return 1
		}
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	allow := kanban.DispatchProfilesAllowlistSummary()
	if opts.JSON {
		fmt.Fprint(c.Stdout, kanban.FormatDiagnosticsJSON(diags, meta, allow))
		return 0
	}
	fmt.Fprint(c.Stdout, kanban.FormatDiagnosticsText(diags, meta, allow))
	return 0
}
