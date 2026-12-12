package tools

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/tts"
)

type voiceFixture struct {
	Find     any
	Provider string
	Key      bool
	Request  struct {
		Path   string
		Params map[string]string
	}
	Status int
	Body   any
	Result map[string]any
}

func speechEnv(t *testing.T) Env {
	t.Helper()
	user := t.TempDir()
	dir := filepath.Join(user, ".hermes")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", user)
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("ELEVENLABS_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("HERMES_SESSION_PLATFORM", "")
	t.Setenv("PATH", t.TempDir())
	return Env{HermesHome: dir, Home: user, Cwd: user, ValidNames: DefaultOneshotNames}
}

func writeSpeechConfig(t *testing.T, env Env, config string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(env.HermesHome, "config.yaml"), []byte("tts:\n"+config), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestOracleSpeech(t *testing.T) {
	var fixture struct {
		Voices []voiceFixture
		Schema map[string]any
		Split  []struct {
			Text   string
			Size   int
			Chunks []string
		}
		Cleaned []struct{ Text, Output string }
	}
	data, err := os.ReadFile("../../testdata/golden/oracle/tts.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(strings.ReplaceAll(string(data), "<HOME>", "~/.hermes")), &fixture); err != nil {
		t.Fatal(err)
	}
	for _, tc := range fixture.Split {
		if got := tts.SplitText(tc.Text, tc.Size); !reflect.DeepEqual(got, tc.Chunks) {
			t.Errorf("split %q: got %q want %q", tc.Text, got, tc.Chunks)
		}
	}
	for _, tc := range fixture.Cleaned {
		if got := tts.PrepareSpokenText(tc.Text); got != tc.Output {
			t.Errorf("clean %q: got %q want %q", tc.Text, got, tc.Output)
		}
	}
	t.Run("schema", func(t *testing.T) {
		env := speechEnv(t)
		writeSpeechConfig(t, env, "  provider: elevenlabs\n")
		tools, err := OpenAITools([]string{"text_to_speech"})
		if err != nil {
			t.Fatal(err)
		}
		fn := tools[0].Function
		delete(fn, "name")
		if !reflect.DeepEqual(fn, fixture.Schema) {
			t.Fatalf("unexpected ElevenLabs schema: %+v", fn)
		}
		deferred := asMap(t, describeDeferred(map[string]any{"names": []any{"text_to_speech"}}, env))["tools"].(map[string]any)
		if !reflect.DeepEqual(deferred["text_to_speech"], fixture.Schema) {
			t.Fatal("deferred schema mismatch")
		}
		writeSpeechConfig(t, env, "  provider: edge\n")
		t.Setenv("ELEVENLABS_API_KEY", "TESTONLY")
		plain, err := OpenAITools([]string{"text_to_speech"})
		if err != nil {
			t.Fatal(err)
		}
		if raw, _ := json.Marshal(plain); strings.Contains(string(raw), "find_voices") {
			t.Fatal("provider-specific fields leaked after profile change")
		}
	})
	for i, tc := range fixture.Voices {
		t.Run(fmt.Sprintf("voice-%02d", i), func(t *testing.T) {
			env := speechEnv(t)
			if tc.Key {
				t.Setenv("ELEVENLABS_API_KEY", "TESTONLY")
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != tc.Request.Path || r.Header.Get("xi-api-key") != "TESTONLY" || r.Header.Get("Accept") != "application/json" {
					t.Errorf("bad search request %s %s", r.Method, r.URL)
				}
				got := map[string]string{}
				for k, v := range r.URL.Query() {
					got[k] = strings.Join(v, ",")
				}
				if !reflect.DeepEqual(got, tc.Request.Params) {
					t.Errorf("got %v want %v", got, tc.Request.Params)
				}
				w.WriteHeader(tc.Status)
				if text, ok := tc.Body.(string); ok {
					io.WriteString(w, text)
				} else {
					json.NewEncoder(w).Encode(tc.Body)
				}
			}))
			defer srv.Close()
			writeSpeechConfig(t, env, fmt.Sprintf("  provider: %s\n  elevenlabs:\n    voice_id: configured9\n    base_url: %s/\n", tc.Provider, srv.URL))
			args := map[string]any{"find_voices": tc.Find}
			var got map[string]any
			if tc.Provider == "elevenlabs" {
				got = asMap(t, ToolCall(map[string]any{"name": "text_to_speech", "arguments": args}, env))
			} else {
				got = asMap(t, TextToSpeech(args, env))
			}
			if !reflect.DeepEqual(got, tc.Result) {
				t.Errorf("got %+v want %+v", got, tc.Result)
			}
		})
	}
}

func TestSpeechSelectionAndChunkDelivery(t *testing.T) {
	env := speechEnv(t)
	t.Setenv("ELEVENLABS_API_KEY", "TESTONLY")
	t.Setenv("OPENAI_API_KEY", "TESTONLY")
	if provider := loadSpeechConfig(env).provider; provider != "edge" {
		t.Fatalf("unexpected default provider %q", provider)
	}
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct{ Text string }
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		if r.Header.Get("xi-api-key") != "TESTONLY" {
			t.Error("missing credential")
		}
		mu.Lock()
		calls = append(calls, filepath.Base(r.URL.Path)+" "+payload.Text)
		mu.Unlock()
		io.WriteString(w, "ID3"+payload.Text)
	}))
	defer srv.Close()
	writeSpeechConfig(t, env, "  provider: elevenlabs\n  elevenlabs:\n    base_url: "+srv.URL+"\n    voice_id: configured9\n    max_text_length: 5\n")
	out := filepath.Join(env.Cwd, "out.mp3")
	if err := os.WriteFile(out, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"text": "alpha beta gamma", "output_path": out, "voice_id": "../invalid"}
	if got := asMap(t, TextToSpeech(args, env)); got["success"] != false || !strings.Contains(got["error"].(string), "Invalid ElevenLabs voice_id") {
		t.Fatal(got)
	}
	args["voice_id"] = "selected10"
	got := asMap(t, TextToSpeech(args, env))
	if got["success"] != true || got["provider"] != "elevenlabs" || got["chunk_count"] != float64(3) || got["delivery_file_count"] != float64(3) || got["voice_compatible"] != false || got["combined_chunks"] != false {
		t.Fatal(got)
	}
	for i, name := range got["file_paths"].([]any) {
		if name != filepath.Join(env.Cwd, fmt.Sprintf("out.part%02d.mp3", i+1)) {
			t.Fatal(name)
		}
		if !strings.Contains(got["media_tag"].(string), "MEDIA:"+name.(string)) {
			t.Fatal(got)
		}
		if data, err := os.ReadFile(name.(string)); err != nil || string(data) != "ID3"+[]string{"alpha", "beta", "gamma"}[i] {
			t.Fatalf("out of order %s %v", data, err)
		}
	}
	if data, _ := os.ReadFile(out); string(data) != "old" {
		t.Fatal("split delivery clobbered pre-existing file")
	}
	got = asMap(t, TextToSpeech(map[string]any{"text": "again", "output_path": out}, env))
	if got["success"] != true {
		t.Fatal(got)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"selected10 alpha", "selected10 beta", "selected10 gamma", "configured9 again"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("%v", calls)
	}
}

func TestSpeechBoundaryAndCleanup(t *testing.T) {
	env := speechEnv(t)
	t.Setenv("ELEVENLABS_API_KEY", "TESTONLY")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			http.Redirect(w, r, "/must-not-follow", 302)
			return
		}
		io.WriteString(w, "ID3abc")
	}))
	defer srv.Close()
	writeSpeechConfig(t, env, "  provider: elevenlabs\n  delivery_profiles:\n    default:\n      max_file_bytes: 5\n  elevenlabs:\n    base_url: "+srv.URL+"\n")
	if got := asMap(t, TextToSpeech(map[string]any{"find_voices": map[string]any{}}, env)); !strings.Contains(got["error"].(string), "HTTP 302") {
		t.Fatal(got)
	}
	for _, path := range []string{"../outside.mp3", "x\nfile.mp3", "x\u2028file.mp3", "MEDIA:/tmp/x", "xMEDIA:'xx'", "~/.ssh/id_rsa", "~/.bashrc", "AGENTS.md"} {
		if _, msg := validateSpeechPath(path, env); msg == "" {
			t.Errorf("unprotected %q", path)
		}
	}
	path := filepath.Join(env.Cwd, "out.mp3")
	if err := os.WriteFile(path, []byte("intact"), 0600); err != nil {
		t.Fatal(err)
	}
	got := asMap(t, TextToSpeech(map[string]any{"text": "speak", "output_path": path}, env))
	if got["success"] != false || !strings.Contains(got["error"].(string), "delivery limit") {
		t.Fatal(got)
	}
	if data, _ := os.ReadFile(path); string(data) != "intact" {
		t.Fatal("failed output clobbered old file")
	}
	if leftovers, _ := filepath.Glob(filepath.Join(env.Cwd, ".hermes-tts-*")); len(leftovers) > 0 {
		t.Fatal(leftovers)
	}
}
