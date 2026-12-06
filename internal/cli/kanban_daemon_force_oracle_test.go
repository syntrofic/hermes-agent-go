package cli

import "testing"

func TestKanbanDaemonForceMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "kanban_daemon_force.json")
}
