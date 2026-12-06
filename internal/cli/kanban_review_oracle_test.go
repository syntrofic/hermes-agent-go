package cli

import "testing"

func TestKanbanReviewMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "kanban_review.json")
}
