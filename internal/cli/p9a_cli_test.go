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

func p9aHome(t *testing.T) string {
	t.Helper()
	home := oneshotHome(t)
	// oneshotHome sets a process OPENAI_API_KEY for older goldens; clear it so
	// P9a cases control credentials explicitly.
	t.Setenv("OPENAI_API_KEY", "")
	os.Unsetenv("OPENAI_API_KEY")
	t.Setenv("OPENROUTER_API_KEY", "")
	os.Unsetenv("OPENROUTER_API_KEY")
	t.Setenv("CUSTOM_BASE_URL", "")
	os.Unsetenv("CUSTOM_BASE_URL")
	t.Setenv("OPENAI_BASE_URL", "")
	os.Unsetenv("OPENAI_BASE_URL")
	return home
}

func TestOneshotDeepSeekMockRequestShape(t *testing.T) {
	home := p9aHome(t)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("model:\n  default: deepseek-chat\n  provider: deepseek\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEEPSEEK_API_KEY", "TESTONLY-deepseek-key-0001")
	var gotPath, gotAuth, gotModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(body, &req)
		gotModel = req.Model
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"P9A_OK\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	t.Setenv("DEEPSEEK_BASE_URL", srv.URL+"/v1")

	code, so, se := run("-z", "hello")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if so != "P9A_OK\n" {
		t.Fatalf("stdout %q", so)
	}
	if gotPath != "/v1/chat/completions" {
		t.Fatalf("path %q", gotPath)
	}
	if gotAuth != "Bearer TESTONLY-deepseek-key-0001" {
		t.Fatalf("authorization was not the expected Bearer fixture")
	}
	if gotModel != "deepseek-chat" {
		t.Fatalf("model %q", gotModel)
	}
	if strings.Contains(so, "TESTONLY-") || strings.Contains(se, "TESTONLY-") {
		t.Fatal("fixture key leaked to output")
	}
}

func TestOneshotOpenRouterHeadersOnMock(t *testing.T) {
	p9aHome(t)
	var gotRef, gotTitle, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRef = r.Header.Get("HTTP-Referer")
		gotTitle = r.Header.Get("X-Title")
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"OR_OK\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	t.Setenv("OPENROUTER_API_KEY", "TESTONLY-openrouter-key-0001")
	t.Setenv("OPENROUTER_BASE_URL", srv.URL+"/v1")
	code, so, se := run("--provider", "openrouter", "-m", "fixture-or-model", "-z", "hi")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q", code, se)
	}
	if so != "OR_OK\n" {
		t.Fatalf("stdout %q", so)
	}
	if gotRef != "https://hermes-agent.nousresearch.com" || gotTitle != "Hermes Agent" {
		t.Fatalf("attribution headers referer=%q title=%q", gotRef, gotTitle)
	}
	if gotAuth != "Bearer TESTONLY-openrouter-key-0001" {
		t.Fatal("authorization was not the expected Bearer fixture")
	}
}

func TestOneshotAnthropicAndOAuthStayUnimplemented(t *testing.T) {
	p9aHome(t)
	t.Setenv("ANTHROPIC_API_KEY", "TESTONLY-anthropic-key-0001")
	code, so, se := run("--provider", "anthropic", "-m", "claude-haiku", "-z", "hi")
	if code != 70 || !strings.Contains(se, "anthropic_messages: not implemented yet") {
		t.Fatalf("anthropic exit %d stderr=%q stdout=%q", code, se, so)
	}
	if so != "" {
		t.Fatalf("stdout %q", so)
	}

	code, so, se = run("--provider", "nous", "-m", "fixture", "-z", "hi")
	if code != 70 || !strings.Contains(se, "OAuth is deferred") {
		t.Fatalf("nous exit %d stderr=%q", code, se)
	}
}

func TestOneshotMissingOpenRouterKeyTypography(t *testing.T) {
	p9aHome(t)
	code, so, se := run("--provider", "openrouter", "-m", "fixture-or-model", "-z", "hi")
	if code != 1 || so != "" {
		t.Fatalf("exit %d stdout=%q stderr=%q", code, so, se)
	}
	if !strings.Contains(se, "No usable credentials found for provider 'openrouter'. Set OPENROUTER_API_KEY.") {
		t.Fatalf("stderr %q", se)
	}
}
