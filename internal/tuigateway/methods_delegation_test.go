package tuigateway

import "testing"

func TestOracleTUIDelegation(t *testing.T) {
	// Process-global pause flag: reset before replay so prior unit tests cannot skew.
	spawnPauseMu.Lock()
	spawnPaused = false
	spawnPauseMu.Unlock()
	replayOracleTUISuite(t, "tui_delegation", nil)
}
