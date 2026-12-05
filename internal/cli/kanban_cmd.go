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
	// Official show has no slug arg — always the resolved current board
	// (HERMES_KANBAN_BOARD / kanban/current / default).
	b := kanban.ShowBoard("")
	fmt.Fprint(c.Stdout, kanban.FormatShow(b))
	return 0
}
