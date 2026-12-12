package tools

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
)

func TestVideoAnalyzeAuxLiveLocal(t *testing.T) {
	srv := httpxtest.New(t)
	srv.Handle("POST", "/v1/chat/completions", httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		var body map[string]any
		_ = json.Unmarshal(rec.Body, &body)
		msgs := body["messages"].([]any)
		user := msgs[0].(map[string]any)
		content := user["content"].([]any)
		part := content[1].(map[string]any)
		vu := part["video_url"].(map[string]any)
		if !strings.HasPrefix(vu["url"].(string), "data:video/mp4;base64,") {
			t.Fatalf("%v", vu)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "A person waves."}}},
		})
	}))
	prevB, prevK, prevM := videoAuxBaseURL, videoAuxAPIKey, videoAuxModel
	t.Cleanup(func() { videoAuxBaseURL, videoAuxAPIKey, videoAuxModel = prevB, prevK, prevM })
	videoAuxBaseURL = srv.URL + "/v1"
	videoAuxAPIKey = "TESTONLY-va"
	videoAuxModel = "mock-video"
	dir := t.TempDir()
	path := filepath.Join(dir, "clip.mp4")
	_ = os.WriteFile(path, []byte("fake-mp4"), 0o644)
	raw := VideoAnalyze(map[string]any{"video_url": path, "question": "what?"}, Env{Cwd: dir, Home: dir})
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m["success"] != true || !strings.Contains(m["analysis"].(string), "waves") {
		t.Fatalf("%v", m)
	}
}

func TestVideoAnalyzeMissingArgs(t *testing.T) {
	raw := VideoAnalyze(map[string]any{}, Env{})
	if !strings.Contains(raw, "video_url is required") {
		t.Fatalf("%s", raw)
	}
	raw = VideoAnalyze(map[string]any{"video_url": "https://example.com/a.mp4"}, Env{})
	if !strings.Contains(raw, "question is required") {
		t.Fatalf("%s", raw)
	}
}

func TestVideoAnalyzeHTTPURL(t *testing.T) {
	srv := httpxtest.New(t)
	srv.Handle("POST", "/v1/chat/completions", httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		var body map[string]any
		_ = json.Unmarshal(rec.Body, &body)
		msgs := body["messages"].([]any)
		user := msgs[0].(map[string]any)
		content := user["content"].([]any)
		vu := content[1].(map[string]any)["video_url"].(map[string]any)
		if vu["url"] != "https://cdn.example.com/clip.mp4" {
			t.Fatalf("%v", vu)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "ok"}}},
		})
	}))
	prevB, prevK, prevM := videoAuxBaseURL, videoAuxAPIKey, videoAuxModel
	t.Cleanup(func() { videoAuxBaseURL, videoAuxAPIKey, videoAuxModel = prevB, prevK, prevM })
	videoAuxBaseURL = srv.URL + "/v1"
	videoAuxAPIKey = "TESTONLY-va"
	videoAuxModel = "mock"
	raw := VideoAnalyze(map[string]any{
		"video_url": "https://cdn.example.com/clip.mp4",
		"question":  "what?",
	}, Env{})
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m["success"] != true || m["analysis"] != "ok" {
		t.Fatalf("%v", m)
	}
}
