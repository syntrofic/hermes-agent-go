package tools

import (
	"strings"
	"unicode"
)

// Test hook: production stays nil (no live TTS providers).
var textToSpeechHook func(text, outputPath string, speed float64, instructions string) map[string]any

func ttsErr(msg string) string {
	return officialJSON(map[string]any{"error": msg, "success": false})
}

func prepareSpokenTextLite(text string) string {
	// Subset of speech.synthesis.text_normalize.prepare_spoken_text: strip
	// think blocks and collapse whitespace. Full markdown/emoji/unit cleanup leftover.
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
		return 0, ""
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

// TextToSpeech is official text_to_speech (arg gate + injectable synthesis backend).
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

	return ttsErr("TTS is unavailable in this environment: no provider credentials configured " +
		"(edge/openai/elevenlabs/xai/minimax/gemini/mistral). Configure via `hermes tools` → TTS " +
		"or set a provider API key, then restart the session.")
}
