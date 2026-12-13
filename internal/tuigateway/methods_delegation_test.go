package tuigateway

import "testing"

func TestOracleTUIDelegation(t *testing.T) {
	replayOracleTUISuite(t, "tui_delegation", nil)
}
