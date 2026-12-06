package cli

import "testing"

func TestKanbanDispatchMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "kanban_dispatch.json")
}
