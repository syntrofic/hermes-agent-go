package tuigateway

import "testing"

func TestOracleTUISessionBranchStored(t *testing.T) {
	replayOracleTUISuite(t, "tui_session_branch_stored", nil)
}
