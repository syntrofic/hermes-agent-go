package tuigateway

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mockVoiceHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir)
	t.Setenv("HERMES_VOICE", "0")
	t.Setenv("HERMES_VOICE_TTS", "0")
	resetVoiceState()
	t.Cleanup(resetVoiceState)
	return dir
}

func TestVoiceCaptureTransport(t *testing.T) {
	dir := mockVoiceHome(t)
	fixtures := map[string]string{
		"config.yaml": `voice:
  record_key: alt+x
  stop_phrases: ["enough"]
stt:
  provider: local_command
`,
		"arecord":   "#!/bin/sh\n/bin/cat \"$HOME/samples\"\n",
		"local-stt": "#!/bin/sh\ntest -s \"$1\" || exit 1\nprintf 'Enough!'\n",
		"samples":   string(bytes.Repeat([]byte{0, 15}, 3200)),
	}
	t.Setenv("HERMES_LOCAL_STT_COMMAND", "local-stt {input_path}")
	for name, body := range fixtures {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	events := make(chan map[string]any, 48)
	c := Conn{LocalOperator: true}
	done := c.bindTransport(context.Background(), func(v any) error {
		p := v.(map[string]any)["params"].(map[string]any)
		if p["session_id"] != "voice-fixture" {
			t.Errorf("wrong event target")
		}
		events <- p
		return nil
	})
	defer done()
	call := func(method, action string) map[string]any {
		t.Helper()
		params := map[string]any{"action": action}
		if method == "voice.record" {
			params["session_id"] = "voice-fixture"
		}
		response := c.HandleRequest(map[string]any{"method": method, "id": 1, "params": params}).(rpcResponse)
		if response.Error != nil {
			t.Fatalf("%s %s: %+v", method, action, response.Error)
		}
		return response.Result.(map[string]any)
	}
	wait := func(kind string) map[string]any {
		t.Helper()
		select {
		case p := <-events:
			if p["type"] != kind {
				t.Fatalf("expected %s, got %s", kind, p["type"])
			}
			return p["payload"].(map[string]any)
		case <-time.After(5 * time.Second):
			t.Fatalf("missing %s", kind)
		}
		return nil
	}
	if p := call("voice.toggle", "on"); p["record_key"] != "alt+x" || p["stop_hint"] != `Say "enough" to end the voice chat.` {
		t.Fatal(p)
	}
	if p := call("voice.toggle", "status"); p["available"] != true {
		t.Fatal(p)
	}
	if p := call("voice.record", "start"); p["status"] != "recording" {
		t.Fatal(p)
	}
	for _, state := range []string{"listening", "transcribing"} {
		if p := wait("voice.status"); p["state"] != state {
			t.Fatal(p)
		}
	}
	if p := wait("voice.transcript"); p["text"] != "Enough!" || p["stop_phrase"] != true {
		t.Fatal(p)
	}
	if p := wait("voice.status"); p["state"] != "idle" {
		t.Fatal(p)
	}
	if call("voice.toggle", "status")["enabled"] != false {
		t.Fatal("spoken stop did not end voice")
	}
	if err := os.WriteFile(filepath.Join(dir, "samples"), make([]byte, 1000), 0600); err != nil {
		t.Fatal(err)
	}
	call("voice.toggle", "on")
	for i := 0; i < 3; i++ {
		call("voice.record", "start")
		if p := wait("voice.status"); p["state"] != "listening" {
			t.Fatal(p)
		}
		if i == 2 {
			if p := wait("voice.transcript"); p["no_speech_limit"] != true {
				t.Fatal(p)
			}
		}
		if p := wait("voice.status"); p["state"] != "idle" {
			t.Fatal(p)
		}
	}
}

func TestVoiceTTSTransport(t *testing.T) {
	dir := mockVoiceHome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		if r.Method != "POST" || r.URL.Path != "/audio/speech" || !strings.Contains(string(data), "offline demo") {
			t.Errorf("unexpected TTS request %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = io.WriteString(w, "ID3TESTONLY")
	}))
	defer server.Close()
	cfg := "tts:\n  provider: openai\n  openai:\n    api_key: TESTONLY\n    base_url: " + server.URL + "\n"
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "afplay"), []byte("#!/bin/sh\n/bin/cat \"$1\" > \"$HOME/result\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	c := Conn{LocalOperator: true}
	done := c.bindTransport(context.Background(), func(v any) error { return nil })
	defer done()
	response := c.HandleLine(`{"method":"voice.tts","id":2,"params":{"text":"offline demo"}}`).(rpcResponse)
	if response.Error != nil || response.Result.(map[string]any)["status"] != "speaking" {
		t.Fatal(response)
	}
	c.transport.workers.Wait()
	if got, err := os.ReadFile(filepath.Join(dir, "result")); err != nil || string(got) != "ID3TESTONLY" {
		t.Fatalf("audio playback failed: %q %v", got, err)
	}
}
