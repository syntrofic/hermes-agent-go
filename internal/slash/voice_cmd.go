package slash

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/voice"
)

// cmdVoice exposes session voice state. The runtime callback owns microphone
// and speech-output checks; the slash layer never probes devices itself.
func cmdVoice(args string, raw string, env *Env) Result {
	_ = raw
	parts := strings.Fields(args)
	if len(parts) == 0 {
		if env.VoiceMode {
			return cmdVoice("off", raw, env)
		}
		return cmdVoice("on", raw, env)
	}
	sub := strings.ToLower(parts[0])
	switch sub {
	case "status":
		return voiceStatus(env)
	case "on", "off", "tts":
		if env.SlashCommand == nil {
			return textResult("Error: /voice is not available in this execution context.")
		}
		return env.SlashCommand("voice", sub)
	default:
		return textResult(voice.FormatUsage(sub))
	}
}

func voiceStatus(env *Env) Result {
	in := voice.StatusInput{}
	if env != nil {
		in.Mode = env.VoiceMode
		in.TTS = env.VoiceTTS
		in.Recording = env.VoiceRecording
		in.RecordKey = env.VoiceRecordKey
	}
	cfg, _ := config.Load(home.ConfigPath())
	if in.RecordKey == "" {
		in.RecordKey = voice.RecordKeyFromConfig(cfg)
	}
	in.STTEnabled, in.STTProvider, in.STTExplicit = voice.STTFromConfig(cfg)
	return textResult(voice.FormatStatus(in))
}
