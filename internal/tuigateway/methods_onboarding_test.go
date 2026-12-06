package tuigateway

import "testing"

func TestOracleTUIOnboarding(t *testing.T) {
	replayOracleTUISuite(t, "tui_onboarding", nil)
}
