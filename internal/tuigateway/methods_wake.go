package tuigateway

import (
	"encoding/base64"
	"strings"
)

// Official methods_voice.py wake.* — unavailable / not_owner paths without the
// speech.wake_word runtime (STT not configured on this build's oracle host).

const wakeSTTHint = "Wake word needs speech-to-text configured — run `hermes tools` (Voice section) or see the voice-mode docs."

func init() {
	Register("wake.status", func(c Conn, rid any, params map[string]any) any {
		surface := strings.ToLower(strings.TrimSpace(strOrEmpty(params["surface"])))
		return OK(rid, wakeStatusResult(surface))
	})

	Register("wake.start", func(c Conn, rid any, params map[string]any) any {
		return OK(rid, map[string]any{
			"started": false,
			"reason":  "unavailable",
			"hint":    wakeSTTHint,
			"capture": "local",
		})
	})

	Register("wake.stop", func(c Conn, rid any, params map[string]any) any {
		return OK(rid, map[string]any{
			"stopped":            false,
			"reason":             "not_owner",
			"disabled_persisted": false,
		})
	})

	Register("wake.pause", func(c Conn, rid any, params map[string]any) any {
		return OK(rid, map[string]any{"paused": false, "reason": "not_owner"})
	})

	Register("wake.resume", func(c Conn, rid any, params map[string]any) any {
		return OK(rid, map[string]any{"resumed": false, "reason": "not_owner"})
	})

	Register("wake.feed", func(c Conn, rid any, params map[string]any) any {
		raw, _ := params["pcm"].(string)
		if raw == "" {
			if s, ok := params["pcm_b64"].(string); ok {
				raw = s
			}
		}
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return Err(rid, 4001, "wake.feed requires base64 pcm")
		}
		if _, err := base64.StdEncoding.DecodeString(raw); err != nil {
			msg := err.Error()
			if strings.Contains(msg, "padding") || strings.Contains(msg, "illegal base64") {
				msg = "Incorrect padding"
			}
			return Err(rid, 4001, "invalid base64 pcm: "+msg)
		}
		return OK(rid, map[string]any{"fed": false, "reason": "not_listening"})
	})
}

func wakeStatusResult(surface string) map[string]any {
	capture := "local"
	if surface == "gui" || surface == "desktop" {
		capture = "client"
	}
	return map[string]any{
		"listening":             false,
		"owned_by_caller":       false,
		"owner_surface":         nil,
		"phrase":                "hey hermes",
		"provider":              "openwakeword",
		"configured_surface":    "auto",
		"input_device":          map[string]any{"selector": nil, "error": "No module named 'numpy'"},
		"available":             false,
		"hint":                  wakeSTTHint,
		"enabled":               false,
		"audio_silent":          false,
		"capture":               capture,
		"local_input_available": false,
		"sample_rate":           16000,
		"frame_length":          1280,
	}
}
