package cli

import "testing"

func TestKanbanDispatchB2MatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "kanban_dispatch_b2.json")
}
