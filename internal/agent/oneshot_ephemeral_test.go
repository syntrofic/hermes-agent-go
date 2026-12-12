package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
)

func TestRunOneshotAppendsPersonalityEphemeral(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HOME", filepath.Join(home, "uh"))
	t.Setenv("OPENAI_API_KEY", "sk-test-not-for-logging")
	t.Setenv("HERMES_EPHEMERAL_SYSTEM_PROMPT", "")
	t.Setenv("TZ", "UTC")
	t.Setenv("NO_COLOR", "1")
	if err := os.MkdirAll(filepath.Join(home, "uh"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := "model:\n  default: mock-model\n  provider: openai\n  base_url: PLACEHOLDER\ndisplay:\n  personality: helpful\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	var captured []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	// rewrite base_url now that we know the mock URL
	cfg = strings.Replace(cfg, "PLACEHOLDER", srv.URL+"/v1", 1)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	code := RunOneshot(context.Background(), io.Discard, &stderr, OneshotOpts{
		Query:   "hi",
		Model:   "mock-model",
		BaseURL: srv.URL + "/v1",
		APIKey:  "sk-test-not-for-logging",
		Client:  &chatcompletions.Client{BaseURL: srv.URL + "/v1", APIKey: "sk-test-not-for-logging"},
	})
	if code != 0 {
		t.Fatalf("exit %d stderr=%q", code, stderr.String())
	}
	var req struct {
		Messages []struct {
			Role, Content string
		} `json:"messages"`
	}
	if err := json.Unmarshal(captured, &req); err != nil {
		t.Fatal(err)
	}
	if len(req.Messages) < 1 || req.Messages[0].Role != "system" {
		t.Fatalf("messages %+v captured=%s", req.Messages, captured)
	}
	sys := req.Messages[0].Content
	want := "You are a helpful, friendly AI assistant."
	if !strings.HasSuffix(sys, "\n\n"+want) {
		t.Fatalf("system must end with personality ephemeral\n--- tail ---\n%q", sys[max(0, len(sys)-160):])
	}
	if !strings.HasPrefix(sys, "You are Hermes Agent, built by Nous Research.") {
		t.Fatalf("stock prefix missing: %q", sys[:min(80, len(sys))])
	}
}

func TestRunOneshotEnvEphemeralWins(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HOME", filepath.Join(home, "uh"))
	t.Setenv("OPENAI_API_KEY", "sk-test-not-for-logging")
	t.Setenv("HERMES_EPHEMERAL_SYSTEM_PROMPT", "ENV-OVERLAY")
	t.Setenv("TZ", "UTC")
	t.Setenv("NO_COLOR", "1")
	_ = os.MkdirAll(filepath.Join(home, "uh"), 0o755)

	var captured []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	_ = os.WriteFile(filepath.Join(home, "config.yaml"), []byte(
		"model:\n  default: mock-model\n  provider: openai\n  base_url: "+srv.URL+"/v1\ndisplay:\n  personality: helpful\n"), 0o600)

	var stderr bytes.Buffer
	code := RunOneshot(context.Background(), io.Discard, &stderr, OneshotOpts{
		Query:   "hi",
		Model:   "mock-model",
		BaseURL: srv.URL + "/v1",
		APIKey:  "sk-test-not-for-logging",
		Client:  &chatcompletions.Client{BaseURL: srv.URL + "/v1", APIKey: "sk-test-not-for-logging"},
	})
	if code != 0 {
		t.Fatalf("exit %d stderr=%q", code, stderr.String())
	}
	var req struct {
		Messages []struct {
			Role, Content string
		} `json:"messages"`
	}
	if err := json.Unmarshal(captured, &req); err != nil {
		t.Fatal(err)
	}
	sys := req.Messages[0].Content
	if !strings.HasSuffix(sys, "\n\nENV-OVERLAY") {
		t.Fatalf("env ephemeral missing: tail %q", sys[max(0, len(sys)-80):])
	}
	if strings.Contains(sys, "helpful, friendly") {
		t.Fatal("env must win over display.personality")
	}
}
