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

func TestImageGenerateEditLiveFAL(t *testing.T) {
	srv := httpxtest.New(t)
	ep := "/fal-ai/flux-2/klein/9b/edit"
	st := ep + "/requests/r1/status"
	res := ep + "/requests/r1"
	srv.Handle("POST", ep, httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		var body map[string]any
		_ = json.Unmarshal(rec.Body, &body)
		urls, _ := body["image_urls"].([]any)
		if body["prompt"] != "make it blue" || len(urls) != 1 {
			t.Fatalf("%v", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"request_id": "r1", "status_url": srv.URL + st, "response_url": srv.URL + res,
		})
	}))
	srv.Handle("GET", st, httpxtest.JSON(http.StatusOK, map[string]any{"status": "COMPLETED"}))
	srv.Handle("GET", res, httpxtest.JSON(http.StatusOK, map[string]any{
		"images": []any{map[string]any{"url": "https://cdn.example.test/edit.png"}},
	}))
	prev := falQueueBase
	t.Cleanup(func() { falQueueBase = prev })
	falQueueBase = srv.URL
	t.Setenv("FAL_KEY", "TESTONLY-edit")
	raw := ImageGenerate(map[string]any{
		"prompt": "make it blue", "image_url": "https://cdn.example.test/src.png",
	}, Env{})
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m["success"] != true || m["modality"] != "image" || m["image"] != "https://cdn.example.test/edit.png" {
		t.Fatalf("%v", m)
	}
}
