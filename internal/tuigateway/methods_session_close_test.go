package tuigateway

import "testing"

func TestOracleTUISessionClose(t *testing.T) {
	replayOracleTUISuite(t, "tui_session_close", func(t *testing.T, env oracleTUIEnv) {
		resetLiveSessions()
	})
}
