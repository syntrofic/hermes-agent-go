package tuigateway

import "testing"

func TestOracleTUIBilling(t *testing.T) {
	replayOracleTUISuite(t, "tui_billing", nil)
}
