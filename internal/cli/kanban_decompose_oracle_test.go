package cli

import "testing"

func TestKanbanDecomposeMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "kanban_decompose.json")
}
