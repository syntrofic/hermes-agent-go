package tuigateway

import "testing"

func TestOracleTUIConfigGet(t *testing.T) {
	replayOracleTUISuite(t, "tui_config_get", nil)
}
