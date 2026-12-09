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
