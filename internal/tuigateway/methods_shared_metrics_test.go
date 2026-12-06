package tuigateway

import "testing"

func TestOracleTUISharedMetrics(t *testing.T) {
	replayOracleTUISuite(t, "tui_shared_metrics", nil)
}
