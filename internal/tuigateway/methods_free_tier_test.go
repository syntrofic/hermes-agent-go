package tuigateway

import "testing"

func TestOracleTUIFreeTier(t *testing.T) {
	replayOracleTUISuite(t, "tui_free_tier", nil)
}
