package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVideoAnalyzeRequiresArgs(t *testing.T) {
	raw := VideoAnalyze(map[string]any{}, Env{})
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m["success"] != false {
		t.Fatalf("%v", m)
	}
}

func TestVideoAnalyzeLocalFormat(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "clip.txt")
	if err := os.WriteFile(bad, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw := VideoAnalyze(map[string]any{"video_url": bad, "question": "what?"}, Env{Cwd: dir, Home: dir})
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m["success"] != false || !strings.Contains(m["error"].(string), "Unsupported video format") {
		t.Fatalf("%v", m)
	}
	good := filepath.Join(dir, "clip.mp4")
	if err := os.WriteFile(good, []byte("fake"), 0o644); err != nil {
		t.Fatal(err)
	}
	prev := videoAnalyzeHook
	t.Cleanup(func() { videoAnalyzeHook = prev })
	videoAnalyzeHook = func(videoURL, question string) map[string]any {
		return map[string]any{"success": true, "analysis": "a person waves"}
	}
	raw = VideoAnalyze(map[string]any{"video_url": good, "question": "what?"}, Env{Cwd: dir, Home: dir})
	_ = json.Unmarshal([]byte(raw), &m)
	if m["success"] != true {
		t.Fatalf("%v", m)
	}
}

func TestVideoGenerateRequiresPrompt(t *testing.T) {
	raw := VideoGenerate(map[string]any{}, Env{})
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m["success"] != false || !strings.Contains(m["error"].(string), "prompt") {
		t.Fatalf("%v", m)
	}
}

func TestVideoGenerateRejectsEdit(t *testing.T) {
	raw := VideoGenerate(map[string]any{"prompt": "x", "operation": "edit"}, Env{})
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m["success"] != false || !strings.Contains(m["error"].(string), "edit/extend") {
		t.Fatalf("%v", m)
	}
}

func TestVideoGenerateHook(t *testing.T) {
	prev := videoGenerateHook
	t.Cleanup(func() { videoGenerateHook = prev })
	videoGenerateHook = func(prompt, aspect, resolution string, duration int, imageURL string, refs []string) map[string]any {
		return map[string]any{"success": true, "video": "https://example.test/v.mp4", "modality": "text", "provider": "mock"}
	}
	raw := Dispatch("video_generate", `{"prompt":"a kite","aspect_ratio":"16:9"}`, Env{})
	if !strings.Contains(raw, "example.test") {
		t.Fatalf("%s", raw)
	}
}
