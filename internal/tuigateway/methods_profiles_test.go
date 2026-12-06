package tuigateway

import "testing"

func TestOracleTUIProfilesCreate(t *testing.T) {
	replayOracleTUISuite(t, "tui_profiles_create", nil)
}
