package cli

import "testing"

func TestKanbanSpecifyMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "kanban_specify.json")
}
