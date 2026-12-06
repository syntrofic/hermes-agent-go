package tools

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTextToSpeechRequiresText(t *testing.T) {
	raw := TextToSpeech(map[string]any{}, Env{})
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m["success"] != false || !strings.Contains(m["error"].(string), "Text is required") {
		t.Fatalf("%v", m)
	}
}

func TestTextToSpeechEmptyAfterCleanup(t *testing.T) {
	raw := TextToSpeech(map[string]any{"text": "<think>only</think>"}, Env{})
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m["success"] != false || !strings.Contains(m["error"].(string), "empty after TTS cleanup") {
		t.Fatalf("%v", m)
	}
}

func TestTextToSpeechSpeedBounds(t *testing.T) {
	raw := TextToSpeech(map[string]any{"text": "hi", "speed": 9.0}, Env{})
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m["success"] != false {
		t.Fatalf("%v", m)
	}
}

func TestTextToSpeechHook(t *testing.T) {
	prev := textToSpeechHook
	t.Cleanup(func() { textToSpeechHook = prev })
	textToSpeechHook = func(text, outputPath string, speed float64, instructions string) map[string]any {
		if text != "Hello world" {
			t.Fatalf("%q", text)
		}
		return map[string]any{"success": true, "file_path": "/tmp/TESTONLY-tts.mp3", "provider": "edge"}
	}
	raw := TextToSpeech(map[string]any{"text": "  Hello   world  "}, Env{})
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m["success"] != true || m["provider"] != "edge" {
		t.Fatalf("%v", m)
	}
}

func TestDispatchTextToSpeech(t *testing.T) {
	prev := textToSpeechHook
	t.Cleanup(func() { textToSpeechHook = prev })
	textToSpeechHook = func(text, outputPath string, speed float64, instructions string) map[string]any {
		return map[string]any{"success": true, "file_path": "/tmp/x.mp3"}
	}
	raw := Dispatch("text_to_speech", `{"text":"hi"}`, Env{})
	if !strings.Contains(raw, "/tmp/x.mp3") {
		t.Fatalf("%s", raw)
	}
}
