package tuigateway

import "testing"

func TestOracleTUISessionEventsForeign(t *testing.T) {
	replayOracleTUISuite(t, "tui_session_events_foreign", func(t *testing.T, env oracleTUIEnv) {
		resetEventsReplayEpochForTest()
	})
}
