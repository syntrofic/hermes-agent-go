package tts_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
	"github.com/syntrofic/hermes-agent-go/internal/tts"
)

func TestSynthesizeElevenLabs(t *testing.T) {
	srv := httpxtest.New(t)
	srv.Handle("POST", "/v1/text-to-speech/pNInz6obpgDQGcFmaJgB", httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		if rec.Header.Get("xi-api-key") != "TESTONLY-el" {
			t.Fatalf("key=%q", rec.Header.Get("xi-api-key"))
		}
		var body map[string]any
		_ = json.Unmarshal(rec.Body, &body)
		if body["text"] != "hello" || body["model_id"] != "eleven_multilingual_v2" {
			t.Fatalf("%v", body)
		}
		if !strings.Contains(r.URL.RawQuery, "output_format=mp3_44100_128") {
			t.Fatalf("query=%q", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3fake"))
	}))
	out := filepath.Join(t.TempDir(), "out.mp3")
	path, err := tts.SynthesizeElevenLabs(context.Background(), "hello", out, tts.ElevenLabsOpts{
		BaseURL: srv.URL + "/v1", APIKey: "TESTONLY-el",
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != "ID3fake" {
		t.Fatalf("%q", raw)
	}
}

func TestSynthesizeElevenLabsRejectsBadVoice(t *testing.T) {
	_, err := tts.SynthesizeElevenLabs(context.Background(), "hi", filepath.Join(t.TempDir(), "a.mp3"), tts.ElevenLabsOpts{
		APIKey: "TESTONLY", VoiceID: "../evil",
	})
	if err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("%v", err)
	}
}
