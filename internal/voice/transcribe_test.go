package voice

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func TestVoiceCaptureAndStops(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir)
	config := `voice:
  stop_phrases: ["  FINISH ", "hey stop"]
  record_key: alt+x
  silence_duration: 0.04
  silence_threshold: true
  max_recording_seconds: 0
stt:
  provider: local
`
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_LOCAL_STT_COMMAND", "")
	t.Setenv("OPENAI_API_KEY", "TESTONLY-do-not-use")
	opts := LoadSettings(dir)
	if opts.STT.Available() || len(opts.Capture) != 0 || opts.RecordKey != "alt+x" || opts.MaxSeconds != 0 || opts.SilenceThreshold != 200 {
		t.Fatal("invalid resolved settings")
	}
	if opts.StopHint() != `Say "finish" to end the voice chat.` || !opts.IsStop(`"FINISH!"`) || opts.IsStop("please finish that") || opts.IsStop("stop") {
		t.Fatal("stop phrase handling")
	}
	stopped := false
	rec := recording{settings: opts, stop: func() { stopped = true }}
	audio := make([]byte, frameBytes*5)
	for i := 0; i < frameBytes*2; i += 2 {
		binary.LittleEndian.PutUint16(audio[i:], 2200)
	}
	_, _ = rec.Write(audio[:37])
	_, _ = rec.Write(audio[37:])
	if !stopped || !rec.speech || len(rec.pcm) != 4*frameBytes {
		t.Fatal("VAD did not stop at silence")
	}
	data := wav(rec.pcm)
	if string(data[:4]) != "RIFF" || binary.LittleEndian.Uint32(data[24:]) != 16000 || !bytes.Equal(data[44:], rec.pcm) {
		t.Fatal("bad WAV")
	}
}

func TestVoiceLocalCommand(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir)
	t.Setenv("OPENAI_API_KEY", "TESTONLY-SENSITIVE")
	helper := filepath.Join(dir, "transcribe")
	script := `#!/bin/sh
test -z "$OPENAI_API_KEY" || exit 7
test -s "$1" || exit 8
test "$3" = "local model" || exit 9
printf '{"text":"fixture transcript"}' > "$2"
`
	if err := os.WriteFile(helper, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	v, err := pyval.FromYAML([]byte(`stt:
  provider: custom
  providers:
    custom:
      type: command
      model: local model
      command: "transcribe {input_path} {output_path} {model}"
      output_format: json
`))
	if err != nil {
		t.Fatal(err)
	}
	transcriber := ResolveTranscriber(v.(*pyval.Map))
	text, err := transcriber.Transcribe(context.Background(), wav([]byte{1, 2, 3, 4}))
	if err != nil || text != "fixture transcript" {
		t.Fatalf("transcript %q: %v", text, err)
	}
}

func TestVoiceOfflineMultipart(t *testing.T) {
	for _, spec := range cloudBackends {
		t.Run(spec.provider, func(t *testing.T) {
			audio := wav(bytes.Repeat([]byte{1, 2}, 1600))
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				key, langKey, path := "model", "language", "/audio/transcriptions"
				if spec.provider == "elevenlabs" {
					key, langKey, path = "model_id", "language_code", "/speech-to-text"
					if r.Header.Get("xi-api-key") != "TESTONLY" {
						t.Error("missing elevenlabs key")
					}
				} else if r.Header.Get("Authorization") != "Bearer TESTONLY" {
					t.Error("missing bearer")
				}
				if spec.provider == "xai" {
					path = "/stt"
				}
				if r.Method != "POST" || r.URL.Path != path || r.FormValue(key) != "test-model" || r.FormValue(langKey) != "de" {
					t.Error("bad form")
				}
				f, _, err := r.FormFile("file")
				if err != nil {
					t.Error("missing recording")
					w.WriteHeader(400)
					return
				}
				defer f.Close()
				got, _ := io.ReadAll(f)
				if !bytes.Equal(got, audio) {
					t.Error("wrong recording")
				}
				_, _ = io.WriteString(w, `{"text":"mock reply"}`)
			}))
			defer srv.Close()
			cfg := pyval.NewMap()
			stt := pyval.NewMap()
			block := pyval.NewMap()
			cfg.Set("stt", stt)
			stt.Set("provider", spec.provider)
			stt.Set("language", "de")
			stt.Set(spec.provider, block)
			block.Set("model", "test-model")
			block.Set("model_id", "test-model")
			block.Set("base_url", srv.URL)
			block.Set("api_key", "TESTONLY")
			tr := ResolveTranscriber(cfg)
			if tr.Provider != spec.provider || tr.base != srv.URL {
				t.Fatal("endpoint not confined to fixture")
			}
			result, err := tr.Transcribe(context.Background(), audio)
			if err != nil || result != "mock reply" {
				t.Fatalf("got %q: %v", result, err)
			}
			tr.base = "http://example.invalid"
			if _, err = tr.Transcribe(context.Background(), audio); err == nil || !strings.Contains(err.Error(), "invalid transcription endpoint") {
				t.Fatal("accepted insecure endpoint")
			}
		})
	}
}
