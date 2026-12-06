package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/tts"
)

var (
	textToSpeechHook     func(text, outputPath string, speed float64, instructions string) map[string]any
	ttsOpenAIBase        string // injectable for httpxtest
	ttsElevenLabsBase    string
	ttsElevenLabsVoiceID string
	ttsElevenLabsModelID string
	ttsEdgeVoice         string
	ttsEdgeWSSURL        string // injectable mock WS
	ttsProviderOverride  string // injectable provider name for tests
	ttsSynthesize        = tts.SynthesizeOpenAI
	ttsSynthesizeEleven  = tts.SynthesizeElevenLabs
	ttsSynthesizeEdge    = tts.SynthesizeEdge
)

func ttsErr(msg string) string {
	return officialJSON(map[string]any{"error": msg, "success": false})
}

func prepareSpokenTextLite(text string) string {
	s := text
	for {
		lower := strings.ToLower(s)
		start := strings.Index(lower, "<think>")
		if start < 0 {
			break
		}
		endRel := strings.Index(lower[start:], "</think>")
		if endRel < 0 {
			s = s[:start]
			break
		}
		s = s[:start] + s[start+endRel+len("</think>"):]
	}
	s = strings.TrimSpace(s)
	var b strings.Builder
	prevSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		prevSpace = false
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func clampTTSSpeed(v any) (float64, string) {
	if v == nil {
		return 1.0, ""
	}
	var f float64
	switch t := v.(type) {
	case float64:
		f = t
	case int:
		f = float64(t)
	case int64:
		f = float64(t)
	default:
		return 0, "speed must be a number between 0.25 and 4.0"
	}
	if f < 0.25 || f > 4.0 {
		return 0, "speed must be between 0.25 and 4.0"
	}
	return f, ""
}

func ttsAPIKey() string {
	for _, k := range []string{"VOICE_TOOLS_OPENAI_KEY", "OPENAI_API_KEY"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

func defaultTTSOutPath(env Env) string {
	home := strings.TrimSpace(env.HermesHome)
	if home == "" {
		home = os.TempDir()
	}
	return filepath.Join(home, "audio_cache", time.Now().UTC().Format("20060102T150405Z")+".mp3")
}

// TextToSpeech synthesizes via OpenAI-compatible /audio/speech when a key is set.
func TextToSpeech(args map[string]any, env Env) string {
	if _, ok := args["find_voices"]; ok && textToSpeechHook == nil {
		return ttsErr("find_voices is not implemented yet in hermes-agent-go (ElevenLabs leftover)")
	}
	text := argString(args, "text", "")
	if strings.TrimSpace(text) == "" {
		return ttsErr("Text is required")
	}
	text = prepareSpokenTextLite(text)
	if text == "" {
		return ttsErr("Text is empty after TTS cleanup")
	}
	speed, serr := clampTTSSpeed(args["speed"])
	if serr != "" {
		return ttsErr(serr)
	}
	instructions := strings.TrimSpace(argString(args, "instructions", ""))
	outputPath := strings.TrimSpace(argString(args, "output_path", ""))
	if outputPath != "" {
		outputPath = expandPath(outputPath, env.Cwd, env.Home)
		if reason := getWriteDeniedError(outputPath, outputPath, env); reason != "" {
			return ttsErr(reason)
		}
	} else {
		outputPath = defaultTTSOutPath(env)
	}

	if textToSpeechHook != nil {
		res := textToSpeechHook(text, outputPath, speed, instructions)
		if res == nil {
			return ttsErr("TTS backend returned no result")
		}
		if _, ok := res["success"]; !ok {
			res["success"] = false
		}
		return officialJSON(res)
	}

	provider := resolveTTSProvider()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	switch provider {
	case "edge":
		voice := ttsEdgeVoice
		if voice == "" {
			voice = strings.TrimSpace(os.Getenv("EDGE_TTS_VOICE"))
		}
		wss := ttsEdgeWSSURL
		path, err := ttsSynthesizeEdge(ctx, text, outputPath, tts.EdgeOpts{
			Voice: voice, Rate: tts.EdgeRateFromSpeed(speed), WSSURL: wss,
		})
		if err != nil {
			return ttsErr("TTS generation failed: " + err.Error())
		}
		return officialJSON(map[string]any{
			"success": true, "file_path": path, "file_paths": []string{path},
			"provider": "edge", "voice_compatible": true, "chunk_count": 1,
		})
	case "elevenlabs":
		key := elevenLabsAPIKey()
		if key == "" {
			return ttsErr("TTS is unavailable: ELEVENLABS_API_KEY is not set. Get one at https://elevenlabs.io/")
		}
		base := ttsElevenLabsBase
		if base == "" {
			base = strings.TrimSpace(os.Getenv("ELEVENLABS_BASE_URL"))
		}
		if base == "" {
			base = tts.DefaultElevenLabsBase
		}
		voice := ttsElevenLabsVoiceID
		if voice == "" {
			voice = strings.TrimSpace(os.Getenv("ELEVENLABS_VOICE_ID"))
		}
		model := ttsElevenLabsModelID
		if model == "" {
			model = strings.TrimSpace(os.Getenv("ELEVENLABS_MODEL_ID"))
		}
		path, err := ttsSynthesizeEleven(ctx, text, outputPath, tts.ElevenLabsOpts{
			BaseURL: base, APIKey: key, VoiceID: voice, ModelID: model,
		})
		if err != nil {
			return ttsErr("TTS generation failed: " + err.Error())
		}
		return officialJSON(map[string]any{
			"success": true, "file_path": path, "file_paths": []string{path},
			"provider": "elevenlabs", "voice_compatible": true, "chunk_count": 1,
		})
	default: // openai-compatible
		key := ttsAPIKey()
		if key == "" {
			return ttsErr("TTS is unavailable in this environment: no provider credentials configured " +
				"(set OPENAI_API_KEY or VOICE_TOOLS_OPENAI_KEY for OpenAI-compatible TTS, or configure via `hermes tools` → TTS).")
		}
		base := ttsOpenAIBase
		if base == "" {
			base = tts.DefaultOpenAIBase
		}
		path, err := ttsSynthesize(ctx, text, outputPath, tts.OpenAIOpts{
			BaseURL: base, APIKey: key, Speed: speed, Instructions: instructions,
		})
		if err != nil {
			return ttsErr("TTS generation failed: " + err.Error())
		}
		return officialJSON(map[string]any{
			"success": true, "file_path": path, "file_paths": []string{path},
			"provider": "openai", "voice_compatible": true, "chunk_count": 1,
		})
	}
}

func resolveTTSProvider() string {
	if p := strings.TrimSpace(strings.ToLower(ttsProviderOverride)); p != "" {
		return p
	}
	for _, k := range []string{"HERMES_TTS_PROVIDER", "TTS_PROVIDER"} {
		if v := strings.TrimSpace(strings.ToLower(os.Getenv(k))); v != "" {
			return v
		}
	}
	// Prefer ElevenLabs when only that key is present.
	if elevenLabsAPIKey() != "" && ttsAPIKey() == "" {
		return "elevenlabs"
	}
	if ttsAPIKey() != "" {
		return "openai"
	}
	// Official default provider is edge (free, no key).
	return "edge"
}

func elevenLabsAPIKey() string {
	return strings.TrimSpace(os.Getenv("ELEVENLABS_API_KEY"))
}
