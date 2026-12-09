package videoanalyze_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
	"github.com/syntrofic/hermes-agent-go/internal/videoanalyze"
)

func TestAnalyzeMultimodal(t *testing.T) {
	srv := httpxtest.New(t)
	srv.Handle("POST", "/v1/chat/completions", httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		if rec.Header.Get("Authorization") != "Bearer TESTONLY-va" {
			t.Fatalf("auth=%q", rec.Header.Get("Authorization"))
		}
		var body map[string]any
		_ = json.Unmarshal(rec.Body, &body)
		msgs := body["messages"].([]any)
		user := msgs[0].(map[string]any)
		content := user["content"].([]any)
		if len(content) != 2 {
			t.Fatalf("%v", content)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "waves crash"}}},
		})
	}))
	out, err := videoanalyze.Analyze(context.Background(), videoanalyze.Opts{
		BaseURL: srv.URL + "/v1", APIKey: "TESTONLY-va", Model: "mock",
		Prompt: "describe", VideoURL: "https://example.com/a.mp4",
	})
	if err != nil || out != "waves crash" {
		t.Fatalf("%q %v", out, err)
	}
}
