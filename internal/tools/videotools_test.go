package tools

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
)

func TestVideoGenerateLiveFAL(t *testing.T) {
	srv := httpxtest.New(t)
	ep := "/fal-ai/pixverse/v6/text-to-video"
	st := ep + "/requests/r1/status"
	res := ep + "/requests/r1"
	srv.Handle("POST", ep, httpxtest.JSON(http.StatusOK, map[string]any{
		"request_id": "r1", "status_url": srv.URL + st, "response_url": srv.URL + res,
	}))
	srv.Handle("GET", st, httpxtest.JSON(http.StatusOK, map[string]any{"status": "COMPLETED"}))
	srv.Handle("GET", res, httpxtest.JSON(http.StatusOK, map[string]any{
		"video": map[string]any{"url": "https://cdn.example.test/v.mp4"},
	}))
	prev := falVideoQueueBase
	t.Cleanup(func() { falVideoQueueBase = prev })
	falVideoQueueBase = srv.URL
	t.Setenv("FAL_KEY", "TESTONLY-video")
	raw := VideoGenerate(map[string]any{"prompt": "a kite in the wind", "aspect_ratio": "16:9", "duration": 5}, Env{})
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m["success"] != true || m["video"] != "https://cdn.example.test/v.mp4" {
		t.Fatalf("%v", m)
	}
}

func TestVideoGenerateRequiresPrompt(t *testing.T) {
	raw := VideoGenerate(map[string]any{}, Env{})
	if !strings.Contains(raw, "prompt") {
		t.Fatalf("%s", raw)
	}
}

func TestVideoGenerateI2VLiveFAL(t *testing.T) {
	srv := httpxtest.New(t)
	ep := "/fal-ai/pixverse/v6/image-to-video"
	st := ep + "/requests/r1/status"
	res := ep + "/requests/r1"
	srv.Handle("POST", ep, httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		var body map[string]any
		_ = json.Unmarshal(rec.Body, &body)
		if body["image_url"] != "https://cdn.example.test/frame.png" || body["prompt"] != "zoom in" {
			t.Fatalf("%v", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"request_id": "r1", "status_url": srv.URL + st, "response_url": srv.URL + res,
		})
	}))
	srv.Handle("GET", st, httpxtest.JSON(http.StatusOK, map[string]any{"status": "COMPLETED"}))
	srv.Handle("GET", res, httpxtest.JSON(http.StatusOK, map[string]any{
		"video": map[string]any{"url": "https://cdn.example.test/i2v.mp4"},
	}))
	prev := falVideoQueueBase
	t.Cleanup(func() { falVideoQueueBase = prev })
	falVideoQueueBase = srv.URL
	t.Setenv("FAL_KEY", "TESTONLY-i2v")
	raw := VideoGenerate(map[string]any{
		"prompt": "zoom in", "image_url": "https://cdn.example.test/frame.png", "aspect_ratio": "16:9",
	}, Env{})
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m["success"] != true || m["modality"] != "image" || m["video"] != "https://cdn.example.test/i2v.mp4" {
		t.Fatalf("%v", m)
	}
}
