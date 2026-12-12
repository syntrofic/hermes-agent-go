package cli

import "testing"

func TestKanbanDispatchBMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "kanban_dispatch_b.json")
}
