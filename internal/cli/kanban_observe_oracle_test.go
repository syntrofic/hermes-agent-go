package cli

import "testing"

func TestKanbanObserveMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "kanban_observe.json")
}
