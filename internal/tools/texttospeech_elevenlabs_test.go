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

func TestTextToSpeechElevenLabsLive(t *testing.T) {
	srv := httpxtest.New(t)
	srv.Handle("POST", "/v1/text-to-speech/pNInz6obpgDQGcFmaJgB", httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		if rec.Header.Get("xi-api-key") != "TESTONLY-el" {
			t.Fatalf("%q", rec.Header.Get("xi-api-key"))
		}
		_, _ = w.Write([]byte("AUD"))
	}))
	prevP, prevB := ttsProviderOverride, ttsElevenLabsBase
	t.Cleanup(func() { ttsProviderOverride, ttsElevenLabsBase = prevP, prevB })
	ttsProviderOverride = "elevenlabs"
	ttsElevenLabsBase = srv.URL + "/v1"
	t.Setenv("ELEVENLABS_API_KEY", "TESTONLY-el")
	dir := t.TempDir()
	out := filepath.Join(dir, "say.mp3")
	raw := TextToSpeech(map[string]any{"text": "hi there", "output_path": out}, Env{Home: dir, HermesHome: dir})
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m["success"] != true || m["provider"] != "elevenlabs" {
		t.Fatalf("%v", m)
	}
	b, _ := os.ReadFile(out)
	if string(b) != "AUD" {
		t.Fatalf("%q", b)
	}
	if !strings.Contains(m["file_path"].(string), "say.mp3") {
		t.Fatalf("%v", m)
	}
}
