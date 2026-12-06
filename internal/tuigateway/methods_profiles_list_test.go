package tuigateway

import "testing"

func TestOracleTUIProfilesList(t *testing.T) {
	replayOracleTUISuite(t, "tui_profiles_list", nil)
}
