package tuigateway

import "testing"

func TestOracleTUIVoice(t *testing.T) {
	replayOracleTUISuite(t, "tui_voice", func(t *testing.T, env oracleTUIEnv) {
		resetVoiceState()
		t.Setenv("PATH", t.TempDir())
		for _, key := range []string{"GROQ_API_KEY", "OPENAI_API_KEY", "MISTRAL_API_KEY", "XAI_API_KEY", "ELEVENLABS_API_KEY", "DEEPINFRA_API_KEY", "HERMES_LOCAL_STT_COMMAND"} {
			t.Setenv(key, "")
		}
	})
}
