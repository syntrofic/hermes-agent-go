package tools

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/tts"
)

func TestSpeechServiceRequests(t *testing.T) {
	for _, tc := range []struct{ provider, key, base, endpoint, fields string }{
		{"xai", "XAI_API_KEY", "/v1", "/v1/tts", "    language: zh\n    speed: 2\n    optimize_streaming_latency: 9\n    text_normalization: true\n"},
		{"minimax", "MINIMAX_CN_API_KEY", "/v1/t2a_v2", "/v1/t2a_v2", "    region: cn\n    group_id: group1\n    voice_id: reader\n"},
		{"minimax", "MINIMAX_API_KEY", "/v1/text_to_speech", "/v1/text_to_speech", "    region: global\n    voice_id: reader\n"},
		{"mistral", "MISTRAL_API_KEY", "", "/v1/audio/speech", "    model: voxtral-test\n    voice_id: narrator\n"},
		{"gemini", "GEMINI_API_KEY", "/v1beta/openai", "/v1beta/models/speech:generateContent", "    model: speech\n    persona_prompt_file: persona.txt\n    voice: Kore\n"},
		{"deepinfra", "DEEPINFRA_API_KEY", "/v1/openai", "/v1/openai/audio/speech", ""},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			env := speechEnv(t)
			t.Setenv("MINIMAX_CN_API_KEY", "")
			t.Setenv("MINIMAX_API_KEY", "")
			t.Setenv(tc.key, "TESTONLY")
			if err := os.WriteFile(filepath.Join(env.HermesHome, "persona.txt"), []byte("\ufeffSay {{transcript}} calmly"), 0600); err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.provider == "gemini" {
					if r.Header.Get("x-goog-api-key") != "TESTONLY" || r.Header.Get("Authorization") != "" {
						t.Error("wrong Gemini credentials")
					}
				} else if r.Header.Get("Authorization") != "Bearer TESTONLY" {
					t.Error("wrong token")
				}
				if tc.provider == "deepinfra" && r.Method == "GET" && r.URL.Path == "/v1/openai/models" {
					if r.URL.Query().Get("filter") != "true" {
						t.Error("missing catalog filter")
					}
					io.WriteString(w, `{"data":[{"id":"chat","metadata":{"tags":["chat"]}},{"id":"read-aloud","metadata":{"tags":["tts"]}}]}`)
					return
				}
				if r.Method != "POST" || r.URL.Path != tc.endpoint {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				switch tc.provider {
				case "xai":
					if body["language"] != "zh" || body["text"] != "Hello" || body["speed"] != 1.5 || body["optimize_streaming_latency"] != float64(2) || body["text_normalization"] != true {
						t.Errorf("payload %+v", body)
					}
					io.WriteString(w, "ID3")
				case "minimax":
					if tc.base == "/v1/t2a_v2" {
						voice, _ := body["voice_setting"].(map[string]any)
						if voice["voice_id"] != "reader" || r.URL.Query().Get("GroupId") != "group1" {
							t.Errorf("payload %+v", body)
						}
						io.WriteString(w, `{"base_resp":{"status_code":0},"data":{"audio":"494433"}}`)
					} else {
						if body["voice_id"] != "reader" {
							t.Errorf("payload %+v", body)
						}
						w.Header().Set("Content-Type", "audio/mpeg")
						io.WriteString(w, "ID3")
					}
				case "mistral":
					if body["model"] != "voxtral-test" || body["voice_id"] != "narrator" || body["response_format"] != "mp3" {
						t.Errorf("payload %+v", body)
					}
					io.WriteString(w, `{"audio_data":"SUQz"}`)
				case "gemini":
					raw, _ := json.Marshal(body)
					for _, want := range []string{"Say Hello calmly", `"voiceName":"Kore"`, `"responseModalities":["AUDIO"]`} {
						if !strings.Contains(string(raw), want) {
							t.Errorf("missing %q from %s", want, raw)
						}
					}
					io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"ok"},{"inlineData":{"data":"AQIDBA=="}}]}}]}`)
				case "deepinfra":
					if body["model"] != "read-aloud" || body["voice"] != "default" || body["input"] != "Hello" {
						t.Errorf("payload %+v", body)
					}
					io.WriteString(w, "ID3")
				}
			}))
			defer srv.Close()
			writeSpeechConfig(t, env, fmt.Sprintf("  provider: %s\n  %s:\n    base_url: %s%s\n%s", tc.provider, tc.provider, srv.URL, tc.base, tc.fields))
			filename := "out.mp3"
			if tc.provider == "gemini" {
				filename = "out.wav"
			}
			got := asMap(t, TextToSpeech(map[string]any{"text": "Hello", "output_path": filename}, env))
			if got["success"] != true || got["provider"] != tc.provider {
				t.Fatal(got)
			}
			b, err := os.ReadFile(filepath.Join(env.Cwd, filename))
			if err != nil {
				t.Fatal(err)
			}
			if tc.provider == "gemini" {
				if len(b) != 48 || string(b[:4]) != "RIFF" || binary.LittleEndian.Uint32(b[24:]) != 24000 || binary.LittleEndian.Uint32(b[40:]) != 4 || string(b[44:]) != "\x01\x02\x03\x04" {
					t.Fatalf("PCM wrap: %x", b)
				}
			} else if string(b) != "ID3" {
				t.Fatalf("audio: %x", b)
			}
		})
	}
}

func TestSpeechMiniMaxRegionBoundary(t *testing.T) {
	for _, tc := range []struct{ region, base string }{
		{"global", "https://api.minimaxi.com/v1/t2a_v2"},
		{"cn", "https://api.minimax.io/foo"},
		{"cn", "https://api.minimax.chat./foo"},
		{"unknown", ""},
	} {
		if _, _, err := tts.MiniMaxCredentials(tc.region, tc.base, "global", "cn"); err == nil {
			t.Fatal(tc)
		}
	}
	base, key, err := tts.MiniMaxCredentials("", "", "", "cn")
	if err != nil || base != "https://api.minimaxi.com/v1/t2a_v2" || key != "cn" {
		t.Fatal("wrong automatic region")
	}
	if _, _, err := tts.MiniMaxCredentials("global", "", "", "cn"); err == nil {
		t.Fatal("cross-region fallback")
	}
}

func TestSpeechOpenAIFormatRetry(t *testing.T) {
	env := speechEnv(t)
	t.Setenv("HERMES_SESSION_PLATFORM", "telegram")
	var calls atomic.Int32
	var previous atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := calls.Add(1)
		id := r.Header.Get("x-idempotency-key")
		if id == "" || previous.Load() == id {
			t.Error("missing or reused idempotency key")
		}
		previous.Store(id)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if r.Header.Get("Authorization") != "Bearer TESTONLY" || body["voice"] != "test" || body["lang_code"] != "en" || body["instructions"] != "calm" || body["speed"] != 1.2 {
			t.Errorf("payload %v", body)
		}
		if i == 1 {
			if body["response_format"] != "opus" {
				t.Error("Opus not requested first")
			}
			http.Error(w, "unsupported response_format", 422)
			return
		}
		if i != 2 || body["response_format"] != "mp3" {
			t.Errorf("unexpected retry %d %v", i, body)
		}
		io.WriteString(w, "ID3mock")
	}))
	defer srv.Close()
	writeSpeechConfig(t, env, fmt.Sprintf("  provider: openai\n  openai:\n    base_url: %s/v1\n    api_key: TESTONLY\n    voice: test\n    language: en\n    speed: 1.2\n", srv.URL))
	got := asMap(t, TextToSpeech(map[string]any{"text": "Hello", "output_path": "out.ogg", "instructions": "calm"}, env))
	if got["success"] != true || got["voice_compatible"] != false || got["file_path"] != filepath.Join(env.Cwd, "out.mp3") || calls.Load() != 2 {
		t.Fatal(got)
	}
}
