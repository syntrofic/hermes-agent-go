package cli

import "testing"

func TestKanbanSwarmMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "kanban_swarm.json")
}
