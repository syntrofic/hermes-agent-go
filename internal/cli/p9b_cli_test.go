package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOneshotAnthropicMockRequestShapeAndLoop(t *testing.T) {
	home := p9aHome(t)
	t.Setenv("ANTHROPIC_API_KEY", "TESTONLY-anthropic-key-0001")
	var paths []string
	var first map[string]any
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.Header.Get("x-api-key") != "TESTONLY-anthropic-key-0001" {
			t.Errorf("missing x-api-key")
		}
		if r.Header.Get("Authorization") != "" {
			t.Errorf("Authorization must not be set for an API key")
		}
		if r.Header.Get("anthropic-version") != "2023-06-01" {
			t.Errorf("version %q", r.Header.Get("anthropic-version"))
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		n++
		if n == 1 {
			first = body
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"read_file\",\"input\":{}}}\n\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"path\\\":\\\"note.txt\\\"}\"}}\n\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"}}\n\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"message_stop\"}\n\n")
			return
		}
		// Second turn: tool result must be a user tool_result, not an OpenAI tool role.
		msgs, _ := body["messages"].([]any)
		found := false
		for _, m := range msgs {
			mm, _ := m.(map[string]any)
			if mm["role"] != "user" {
				continue
			}
			if content, ok := mm["content"].([]any); ok {
				for _, b := range content {
					bm, _ := b.(map[string]any)
					if bm["type"] == "tool_result" && bm["tool_use_id"] == "toolu_1" {
						found = true
					}
				}
			}
		}
		if !found {
			t.Errorf("second request missing tool_result: %s", raw)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"ANTH_OK\"}}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"message_stop\"}\n\n")
	}))
	t.Cleanup(srv.Close)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(
		"model:\n  default: anthropic/claude-haiku-4.5\n  provider: anthropic\n  base_url: "+srv.URL+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "note.txt"), []byte("secret-payload\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(cwd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldwd) })

	code, so, se := run("--provider", "anthropic", "-z", "read the note")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if so != "ANTH_OK\n" {
		t.Fatalf("stdout %q", so)
	}
	for _, p := range paths {
		if p != "/v1/messages" {
			t.Fatalf("path %q", p)
		}
	}
	if first["model"] != "claude-haiku-4-5" {
		t.Fatalf("model %v", first["model"])
	}
	if first["stream"] != true {
		t.Fatalf("stream %v", first["stream"])
	}
	if first["max_tokens"] != float64(16384) {
		t.Fatalf("max_tokens %v", first["max_tokens"])
	}
	if _, ok := first["system"]; !ok {
		t.Fatal("missing system")
	}
	tools, _ := first["tools"].([]any)
	if len(tools) == 0 {
		t.Fatal("missing tools")
	}
	tool0, _ := tools[0].(map[string]any)
	if _, ok := tool0["input_schema"]; !ok {
		t.Fatalf("tools shape %v", tool0)
	}
	if strings.Contains(so, "TESTONLY-") || strings.Contains(se, "TESTONLY-") {
		t.Fatal("key leaked")
	}
}

func TestOneshotAnthropicMissingKeyTypography(t *testing.T) {
	p9aHome(t)
	code, so, se := run("--provider", "anthropic", "-m", "claude-haiku-4-5", "-z", "hi")
	if code != 1 || so != "" {
		t.Fatalf("exit %d stdout=%q stderr=%q", code, so, se)
	}
	if !strings.Contains(se, "No usable credentials found for provider 'anthropic'. Set ANTHROPIC_API_KEY.") {
		t.Fatalf("stderr %q", se)
	}
}

func TestOneshotAnthropicOAuthTokenStaysUnimplemented(t *testing.T) {
	p9aHome(t)
	// Official OAuth/setup token shape; must not be sent as x-api-key or dialed.
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-oat-TESTONLY")
	if err := os.WriteFile(filepath.Join(p9aHome(t), "config.yaml"), []byte(
		"model:\n  default: claude-haiku-4-5\n  provider: anthropic\n  base_url: http://127.0.0.1:1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, so, se := run("--provider", "anthropic", "-m", "claude-haiku-4-5", "-z", "hi")
	if code != 70 || !strings.Contains(se, "OAuth is deferred") {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if so != "" {
		t.Fatalf("stdout %q", so)
	}
}
