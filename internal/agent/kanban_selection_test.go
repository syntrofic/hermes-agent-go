package agent

import (
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func TestKanbanWorkerSelectionIncludesHandoffTools(t *testing.T) {
	t.Setenv("HERMES_KANBAN_TASK", "task-1")
	t.Setenv("HERMES_DELEGATED_CHILD_CONTEXT", "")
	cfg := pyval.NewMap()
	names := applyKanbanWorkerSelection([]string{"terminal"}, cfg)
	for _, required := range []string{"terminal", "kanban_complete", "kanban_request_review", "kanban_heartbeat"} {
		if !nameIn(required, names) {
			t.Fatalf("missing %s from %v", required, names)
		}
	}
	for _, forbidden := range []string{"kanban_list", "kanban_unblock"} {
		if nameIn(forbidden, names) {
			t.Fatalf("worker received %s in %v", forbidden, names)
		}
	}
}
