package cli

import "testing"

func TestKanbanPollMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "kanban_poll.json")
}
