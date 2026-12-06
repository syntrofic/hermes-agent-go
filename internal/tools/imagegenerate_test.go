package tools

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
)

func TestImageGenerateRequiresPrompt(t *testing.T) {
	raw := ImageGenerate(map[string]any{}, Env{})
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m["success"] != false {
		t.Fatalf("%v", m)
	}
}

func TestImageGenerateLiveFALQueue(t *testing.T) {
	srv := httpxtest.New(t)
	modelPath := "/fal-ai/flux-2/klein/9b"
	statusPath := modelPath + "/requests/r1/status"
	resultPath := modelPath + "/requests/r1"
	srv.Handle("POST", modelPath, httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"request_id": "r1", "status_url": srv.URL + statusPath, "response_url": srv.URL + resultPath,
		})
	}))
	srv.Handle("GET", statusPath, httpxtest.JSON(http.StatusOK, map[string]any{"status": "COMPLETED"}))
	srv.Handle("GET", resultPath, httpxtest.JSON(http.StatusOK, map[string]any{
		"images": []any{map[string]any{"url": "https://cdn.example.test/a.png"}},
	}))

	prevBase := falQueueBase
	t.Cleanup(func() { falQueueBase = prevBase })
	falQueueBase = srv.URL
	t.Setenv("FAL_KEY", "TESTONLY-fal-live")

	raw := ImageGenerate(map[string]any{"prompt": "a kite", "aspect_ratio": "landscape"}, Env{})
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	if m["success"] != true || m["image"] != "https://cdn.example.test/a.png" {
		t.Fatalf("%v", m)
	}
}

var osGetenvFAL = true // placate unused in older drafts

func TestImageGenerateNoKey(t *testing.T) {
	t.Setenv("FAL_KEY", "")
	falQueueBase = ""
	raw := ImageGenerate(map[string]any{"prompt": "x"}, Env{})
	if !strings.Contains(raw, "FAL_KEY") {
		t.Fatalf("%s", raw)
	}
}

func TestDispatchImageGenerateFAL(t *testing.T) {
	srv := httpxtest.New(t)
	modelPath := "/fal-ai/flux-2/klein/9b"
	statusPath := modelPath + "/requests/r1/status"
	resultPath := modelPath + "/requests/r1"
	srv.Handle("POST", modelPath, httpxtest.JSON(http.StatusOK, map[string]any{
		"request_id": "r1", "status_url": srv.URL + statusPath, "response_url": srv.URL + resultPath,
	}))
	srv.Handle("GET", statusPath, httpxtest.JSON(http.StatusOK, map[string]any{"status": "COMPLETED"}))
	srv.Handle("GET", resultPath, httpxtest.JSON(http.StatusOK, map[string]any{
		"images": []any{map[string]any{"url": "https://cdn.example.test/d.png"}},
	}))
	falQueueBase = srv.URL
	t.Cleanup(func() { falQueueBase = "" })
	t.Setenv("FAL_KEY", "TESTONLY-dispatch")
	raw := Dispatch("image_generate", `{"prompt":"hi"}`, Env{})
	if !strings.Contains(raw, "cdn.example.test/d.png") {
		t.Fatalf("%s", raw)
	}
}
