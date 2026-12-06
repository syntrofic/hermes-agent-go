package cli

import "testing"

func TestKanbanTaskWriteMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "kanban_task_write.json")
}
