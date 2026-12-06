package cli

import "testing"

func TestKanbanBoardsMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "kanban_boards.json")
}
