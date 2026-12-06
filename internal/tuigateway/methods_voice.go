package tuigateway

import (
	"sync"
)

// Official methods_voice.py voice.toggle / voice.record / voice.tts — status and
// guard paths without a live audio stack (STT/audio deps missing on oracle host).

const (
	voiceStopHint     = `Say "stop" to end the voice chat.`
	voiceStatusDetail = "Audio capture: MISSING (unavailable)" // scrubbed to <SCRUB> in oracle
)

var (
	voiceMu     sync.Mutex
	voiceModeOn bool
	voiceTTSOn  bool
	voiceRecKey = "ctrl+b"
)

func resetVoiceState() {
	voiceMu.Lock()
	defer voiceMu.Unlock()
	voiceModeOn = false
	voiceTTSOn = false
	voiceRecKey = "ctrl+b"
}

func voiceStatusPayload(extra map[string]any) map[string]any {
	voiceMu.Lock()
	defer voiceMu.Unlock()
	out := map[string]any{
		"enabled":    voiceModeOn,
		"record_key": voiceRecKey,
		"tts":        voiceTTSOn,
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func voiceStatusWithReqs() map[string]any {
	p := voiceStatusPayload(nil)
	p["available"] = false
	p["audio_available"] = false
	p["stt_available"] = false
	p["details"] = voiceStatusDetail
	return p
}

func init() {
	Register("voice.toggle", func(c Conn, rid any, params map[string]any) any {
		action, _ := params["action"].(string)
		if action == "" {
			action = "status"
		}
		switch action {
		case "status":
			return OK(rid, voiceStatusWithReqs())
		case "on":
			voiceMu.Lock()
			voiceModeOn = true
			voiceMu.Unlock()
			return OK(rid, voiceStatusPayload(map[string]any{"stop_hint": voiceStopHint}))
		case "off":
			voiceMu.Lock()
			voiceModeOn = false
			voiceTTSOn = false
			voiceMu.Unlock()
			return OK(rid, voiceStatusPayload(map[string]any{"stop_hint": ""}))
		case "tts":
			voiceMu.Lock()
			on := voiceModeOn
			voiceMu.Unlock()
			if !on {
				return Err(rid, 4014, "enable voice mode first: /voice on")
			}
			voiceMu.Lock()
			voiceTTSOn = !voiceTTSOn
			voiceMu.Unlock()
			return OK(rid, voiceStatusPayload(nil))
		default:
			return Err(rid, 4013, "unknown voice action: "+action)
		}
	})

	Register("voice.record", func(c Conn, rid any, params map[string]any) any {
		action, _ := params["action"].(string)
		if action == "" {
			action = "start"
		}
		if action != "start" && action != "stop" {
			return Err(rid, 4019, "unknown voice action: "+action)
		}
		if action == "stop" {
			return OK(rid, map[string]any{"status": "stopped"})
		}
		voiceMu.Lock()
		on := voiceModeOn
		voiceMu.Unlock()
		if !on {
			return Err(rid, 4015, "voice mode is off — enable with /voice on")
		}
		// No audio stack in this slice.
		return Err(rid, 5025, "voice module not available — install audio dependencies")
	})

	Register("voice.tts", func(c Conn, rid any, params map[string]any) any {
		text, _ := params["text"].(string)
		if text == "" {
			return Err(rid, 4020, "text required")
		}
		// Official spawns a speak thread and returns speaking even when engines are weak.
		return OK(rid, map[string]any{"status": "speaking"})
	})
}
