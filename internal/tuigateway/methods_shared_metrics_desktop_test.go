package tuigateway

import "testing"

func TestOracleTUISharedMetricsDesktop(t *testing.T) {
	replayOracleTUISuite(t, "tui_shared_metrics_desktop", nil)
}
