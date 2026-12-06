package tts_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
	"github.com/syntrofic/hermes-agent-go/internal/tts"
)

func TestSynthesizeOpenAI(t *testing.T) {
	srv := httpxtest.New(t)
	srv.Handle("POST", "/v1/audio/speech", httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		if rec.Header.Get("Authorization") != "Bearer TESTONLY-oai" {
			t.Fatalf("auth=%q", rec.Header.Get("Authorization"))
		}
		var body map[string]any
		_ = json.Unmarshal(rec.Body, &body)
		if body["input"] != "hello" || body["model"] == "" {
			t.Fatalf("%v", body)
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3TESTONLY"))
	}))
	out := filepath.Join(t.TempDir(), "a.mp3")
	path, err := tts.SynthesizeOpenAI(context.Background(), "hello", out, tts.OpenAIOpts{
		BaseURL: srv.URL + "/v1", APIKey: "TESTONLY-oai",
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "ID3TESTONLY" {
		t.Fatalf("%q %v", b, err)
	}
}
