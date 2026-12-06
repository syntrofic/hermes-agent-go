package tools

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestImageGenerateRequiresPrompt(t *testing.T) {
	raw := ImageGenerate(map[string]any{}, Env{})
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	if m["success"] != false || !strings.Contains(m["error"].(string), "prompt") {
		t.Fatalf("%v", m)
	}
}

func TestImageGenerateInvalidAspect(t *testing.T) {
	raw := ImageGenerate(map[string]any{"prompt": "a cat", "aspect_ratio": "wide"}, Env{})
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m["success"] != false || m["error_type"] != "ValidationError" {
		t.Fatalf("%v", m)
	}
}

func TestImageGenerateNoBackend(t *testing.T) {
	t.Setenv("FAL_KEY", "")
	raw := ImageGenerate(map[string]any{"prompt": "a cat"}, Env{})
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m["success"] != false {
		t.Fatalf("%v", m)
	}
	if !strings.Contains(m["error"].(string), "FAL_KEY") {
		t.Fatalf("%v", m)
	}
}

func TestImageGenerateHook(t *testing.T) {
	prev := imageGenerateHook
	t.Cleanup(func() { imageGenerateHook = prev })
	imageGenerateHook = func(prompt, aspect, model string, sources []string) map[string]any {
		if prompt != "red cube" || aspect != "square" {
			t.Fatalf("%s %s", prompt, aspect)
		}
		return map[string]any{"success": true, "image": "https://example.test/img.png", "modality": "text", "upscaled": false}
	}
	raw := ImageGenerate(map[string]any{"prompt": "red cube", "aspect_ratio": "square"}, Env{})
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m["success"] != true || m["image"] != "https://example.test/img.png" {
		t.Fatalf("%v", m)
	}
}

func TestDispatchImageGenerate(t *testing.T) {
	prev := imageGenerateHook
	t.Cleanup(func() { imageGenerateHook = prev })
	imageGenerateHook = func(prompt, aspect, model string, sources []string) map[string]any {
		return map[string]any{"success": true, "image": "https://example.test/x.png", "modality": "text"}
	}
	raw := Dispatch("image_generate", `{"prompt":"hi"}`, Env{})
	if !strings.Contains(raw, "example.test") {
		t.Fatalf("%s", raw)
	}
}
