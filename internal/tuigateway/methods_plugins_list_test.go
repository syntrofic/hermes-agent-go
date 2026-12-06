package tuigateway

import "testing"

func TestOracleTUIPluginsManage(t *testing.T) {
	replayOracleTUISuite(t, "tui_plugins_manage", nil)
}
