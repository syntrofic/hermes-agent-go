package tuigateway

import "testing"

func TestOracleTUIApprovalComplete(t *testing.T) {
	replayOracleTUISuite(t, "tui_approval_complete", nil)
}
