package cli

import "testing"

func TestKanbanAttachMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "kanban_attach.json")
}
