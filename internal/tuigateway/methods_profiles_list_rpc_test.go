package tuigateway

import "testing"

func TestOracleTUIProfilesListRPC(t *testing.T) {
	replayOracleTUISuite(t, "tui_profiles_list_rpc", nil)
}
