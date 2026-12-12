package cli

import "testing"

func TestWorktreeMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "worktree.json")
}
