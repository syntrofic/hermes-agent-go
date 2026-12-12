package cli

import "testing"

func TestApprovalsMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "approvals.json")
}
