package cli

import "testing"

func TestKanbanLeftoverAMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "kanban_leftover_a.json")
}
