package tuigateway

import "testing"

func TestOracleTUIVoice(t *testing.T) {
	replayOracleTUISuite(t, "tui_voice", func(t *testing.T, env oracleTUIEnv) {
		resetVoiceState()
	})
}
