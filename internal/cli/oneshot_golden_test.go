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

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/prompt"
	"github.com/syntrofic/hermes-agent-go/internal/store"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
	"github.com/syntrofic/hermes-agent-go/internal/toolsets"
)

func setMockEndpoint(t *testing.T, url string) {
	t.Helper()
	// Official auto path does not use OPENAI_BASE_URL as the request URL;
	// CUSTOM_BASE_URL does. OPENAI_BASE_URL remains so OPENAI_API_KEY is
	// host-gated to this origin only.
	t.Setenv("CUSTOM_BASE_URL", url)
	t.Setenv("OPENAI_BASE_URL", url)
}

func oneshotHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	t.Setenv("HERMES_PLUGIN_CATALOG", "")
	t.Setenv("PYTHONPATH", "")
	t.Setenv("VIRTUAL_ENV", "")
	t.Setenv("HOME", filepath.Join(home, "uh"))
	if err := os.MkdirAll(filepath.Join(home, "uh"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TERM", "dumb")
	t.Setenv("NO_COLOR", "1")
	t.Setenv("TZ", "UTC")
	t.Setenv("OPENAI_API_KEY", "sk-test-not-for-logging")
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("model: mock-model\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestOneshotCLIAgainstMock(t *testing.T) {
	home := oneshotHome(t)
	var captured []byte
	var seenAuth bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Method != http.MethodPost {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") == "Bearer sk-test-not-for-logging" {
			seenAuth = true
		}
		captured, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"MOCK_REPLY\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	setMockEndpoint(t, srv.URL)

	code, so, se := run("-z", "say hi")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if so != "MOCK_REPLY\n" {
		t.Fatalf("stdout %q", so)
	}
	if strings.Contains(so, "sk-test") || strings.Contains(se, "sk-test") {
		t.Fatal("API key leaked to output")
	}
	if !seenAuth {
		t.Error("Authorization header missing")
	}

	var req struct {
		Model           string `json:"model"`
		ReasoningEffort string `json:"reasoning_effort"`
		Stream          bool   `json:"stream"`
		StreamOptions   struct {
			IncludeUsage bool `json:"include_usage"`
		} `json:"stream_options"`
		Messages []struct {
			Role, Content string
		} `json:"messages"`
		Tools []tools.OpenAITool `json:"tools"`
	}
	if err := json.Unmarshal(captured, &req); err != nil {
		t.Fatal(err)
	}
	if req.Model != "mock-model" || !req.Stream || !req.StreamOptions.IncludeUsage || req.ReasoningEffort != "medium" {
		t.Errorf("wire scalars %+v %+v", req.Model, req)
	}
	if len(req.Messages) != 2 || req.Messages[1].Role != "user" || req.Messages[1].Content != "say hi" {
		t.Fatalf("messages %+v", req.Messages)
	}
	sys := req.Messages[0].Content
	if req.Messages[0].Role != "system" || !strings.HasPrefix(sys, "You are Hermes Agent, built by Nous Research.") {
		t.Errorf("system prefix %q", sys[:min(80, len(sys))])
	}
	if strings.Contains(sys, prompt.C.SteerChannelNote) && prompt.C.SteerChannelNote != "" {
		t.Error("oneshot system prompt should omit STEER_CHANNEL_NOTE")
	}
	if !strings.Contains(sys, "## Skills") {
		t.Error("skills index missing from system prompt")
	}
	cfg, _ := config.Load(filepath.Join(home, "config.yaml"))
	if cfg == nil {
		t.Fatal("missing config")
	}
	names, _ := toolsets.NewView(cfg).SelectToolNames(cfg, "cli", nil, cfg.M)
	names = orderCLIOneshotTools(names)
	assembly := tools.AssembleToolNames(names, cfg)
	wantTools, err := tools.OpenAITools(assembly.Names)
	if err != nil {
		t.Fatal(err)
	}
	if len(req.Tools) != len(wantTools) {
		t.Errorf("tools %d want %d", len(req.Tools), len(wantTools))
	}
	for i := range wantTools {
		gb, _ := json.Marshal(req.Tools[i])
		wb, _ := json.Marshal(wantTools[i])
		if string(gb) != string(wb) {
			t.Errorf("live tool %d != official schema %v", i, wantTools[i].Function["name"])
		}
	}

	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sessions, err := db.ListSessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("sessions %d", len(sessions))
	}
	s := sessions[0]
	if s.Model != "mock-model" || s.CreatedSource != "oneshot" || s.Source != "local" {
		t.Errorf("session meta %+v", s)
	}
	if len(s.ID) < len("20060102_150405_abcdef") {
		t.Errorf("session id %q", s.ID)
	}
	msgs, err := db.ListMessages(s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 || msgs[0].Role != "user" || msgs[0].Content != "say hi" || msgs[1].Role != "assistant" || msgs[1].Content != "MOCK_REPLY" {
		t.Fatalf("messages %+v", msgs)
	}
}

func orderCLIOneshotTools(names []string) []string {
	set := map[string]bool{}
	for _, name := range names {
		set[name] = true
	}
	out := make([]string, 0, len(names))
	for _, name := range tools.DefaultOneshotNames {
		if set[name] {
			out = append(out, name)
			delete(set, name)
		}
	}
	for _, name := range names {
		if set[name] {
			out = append(out, name)
			delete(set, name)
		}
	}
	return out
}

func TestChatQueryOneshotNonTTY(t *testing.T) {
	oneshotHome(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"FROM_CHAT\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	setMockEndpoint(t, srv.URL)
	// run() writes to bytes.Buffer (not a TTY), so -q without --oneshot exits after the answer.
	code, so, se := run("chat", "-q", "say hi")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q", code, se)
	}
	if so != "FROM_CHAT\n" {
		t.Fatalf("stdout %q", so)
	}
}

func TestOneshotRequiresBaseURL(t *testing.T) {
	oneshotHome(t)
	t.Setenv("OPENAI_BASE_URL", "")
	t.Setenv("CUSTOM_BASE_URL", "")
	t.Setenv("OPENROUTER_BASE_URL", "")
	t.Setenv("OPENROUTER_API_KEY", "")
	os.Unsetenv("CUSTOM_BASE_URL")
	os.Unsetenv("OPENROUTER_BASE_URL")
	os.Unsetenv("OPENROUTER_API_KEY")
	code, so, se := run("-z", "say hi")
	if code != 1 {
		t.Fatalf("exit %d stdout=%q stderr=%q", code, so, se)
	}
	// Official auto path defaults to OpenRouter but must not dial it without a key.
	if !strings.Contains(se, "No LLM provider configured. Run `hermes model`") {
		t.Errorf("stderr %q", se)
	}
	if so != "" {
		t.Errorf("stdout should be empty, got %q", so)
	}
}

func TestOneshotToolLoopCLI(t *testing.T) {
	home := oneshotHome(t)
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

	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"c1\",\"type\":\"function\",\"function\":{\"name\":\"read_file\",\"arguments\":\"{\\\"path\\\":\\\"note.txt\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"FOUND_IT\"},\"finish_reason\":\"stop\"}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	setMockEndpoint(t, srv.URL)

	code, so, se := run("-z", "read the note")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q", code, se)
	}
	if so != "FOUND_IT\n" {
		t.Fatalf("stdout %q stderr=%q", so, se)
	}
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sessions, err := db.ListSessions()
	if err != nil || len(sessions) != 1 {
		t.Fatalf("sessions %v %v", sessions, err)
	}
	msgs, err := db.ListMessages(sessions[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	roles := []string{}
	for _, m := range msgs {
		roles = append(roles, m.Role)
	}
	// user, assistant(tool_calls), tool, assistant(final)
	if strings.Join(roles, ",") != "user,assistant,tool,assistant" {
		t.Fatalf("roles %v", roles)
	}
	if msgs[2].ToolCallID != "c1" || msgs[2].ToolName != "read_file" || !strings.Contains(msgs[2].Content, "1|secret-payload") {
		t.Fatalf("tool row %+v", msgs[2])
	}
	if msgs[3].Content != "FOUND_IT" {
		t.Fatalf("final %q", msgs[3].Content)
	}
}
