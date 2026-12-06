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

func TestTextToSpeechOpenAILive(t *testing.T) {
	srv := httpxtest.New(t)
	srv.Handle("POST", "/v1/audio/speech", httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("FAKEMP3"))
	}))
	prev := ttsOpenAIBase
	t.Cleanup(func() { ttsOpenAIBase = prev })
	ttsOpenAIBase = srv.URL + "/v1"
	t.Setenv("OPENAI_API_KEY", "TESTONLY-tts")
	home := t.TempDir()
	raw := TextToSpeech(map[string]any{"text": "Hello world"}, Env{HermesHome: home})
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	if m["success"] != true {
		t.Fatalf("%v", m)
	}
	path, _ := m["file_path"].(string)
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "FAKEMP3" {
		t.Fatalf("%q %v path=%s", b, err, path)
	}
	if !strings.Contains(path, filepath.Join(home, "audio_cache")) {
		t.Fatalf("path=%s", path)
	}
}

func TestTextToSpeechRequiresText(t *testing.T) {
	raw := TextToSpeech(map[string]any{}, Env{})
	if !strings.Contains(raw, "Text is required") {
		t.Fatalf("%s", raw)
	}
}
