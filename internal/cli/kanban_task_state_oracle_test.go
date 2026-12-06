package cli

import "testing"

func TestKanbanTaskStateMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "kanban_task_state.json")
}
