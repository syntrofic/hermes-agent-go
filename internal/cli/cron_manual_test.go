package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/cron"
)

func TestCronManualPromptLocalMock(t *testing.T) {
	h := oneshotHome(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/v1/chat/completions" || !strings.Contains(string(data), "test-only cron request") {
			t.Error("unexpected request")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"MOCK_CRON_REPLY\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	setMockEndpoint(t, srv.URL)
	if rc, out, se := run("cron", "create", "in 1h", "test-only cron request", "--name", "cron-llm"); rc != 0 {
		t.Fatalf("%d %q %q", rc, out, se)
	}
	if rc, out, se := run("cron", "run", "cron-llm"); rc != 0 || !strings.Contains(out, "Ran now: succeeded.") {
		t.Fatalf("%d %q %q", rc, out, se)
	}
	files, _ := filepath.Glob(filepath.Join(h, "cron", "output", "*", "*.md"))
	if len(files) != 1 {
		t.Fatalf("outputs: %v", files)
	}
	b, err := os.ReadFile(files[0])
	if err != nil || !strings.Contains(string(b), "MOCK_CRON_REPLY") {
		t.Fatalf("%q %v", b, err)
	}
}

func TestCronToolsetPolicy(t *testing.T) {
	h := oneshotHome(t)
	for _, tc := range []struct {
		name, cfg, job  string
		allowed, denied []string
		fail            bool
	}{
		{"empty list", "", "[]", nil, []string{"read_file", "terminal", "tool_call", "cronjob_manage"}, false},
		{"job beats platform", "platform_toolsets:\n  cron: [web]\n", `["file"]`, []string{"read_file"}, []string{"terminal", "web_search"}, false},
		{"platform only", "platform_toolsets:\n  cron: [file]\n", "", []string{"read_file"}, []string{"terminal", "web_search"}, false},
		{"global denies", "agent:\n  disabled_toolsets: [terminal]\n", `["terminal","file","cronjob","messaging","clarify"]`, []string{"read_file"}, []string{"terminal", "process_manage", "cronjob_manage", "send_message", "clarify"}, false},
		{"schedule opt in", "cron:\n  allow_agent_scheduling: true\n", `["cronjob"]`, []string{"cronjob_manage"}, []string{"terminal"}, false},
		{"malformed config", "platform_toolsets:\n  cron: broken\n", "", nil, nil, true},
		{"malformed job", "", `"file"`, nil, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(h, "config.yaml"), []byte(tc.cfg), 0600); err != nil {
				t.Fatal(err)
			}
			got, err := cronToolNames(cron.Job{Extra: map[string]json.RawMessage{"enabled_toolsets": json.RawMessage(tc.job)}})
			if (err != nil) != tc.fail {
				t.Fatalf("tools=%v err=%v", got, err)
			}
			for _, name := range tc.allowed {
				if !slices.Contains(got, name) {
					t.Errorf("%s missing from %v", name, got)
				}
			}
			for _, name := range tc.denied {
				if slices.Contains(got, name) {
					t.Errorf("%s unexpectedly available in %v", name, got)
				}
			}
		})
	}
}

func TestCronZeroToolsRejectsFabricatedCalls(t *testing.T) {
	h := oneshotHome(t)
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var req struct {
			Tools    []any `json:"tools"`
			Messages []struct {
				Role    string
				Content any
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if len(req.Tools) != 0 {
			t.Errorf("zero allowlist advertised %d tools", len(req.Tools))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if calls == 1 {
			io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","type":"function","function":{"name":"read_file","arguments":"{}"}},{"index":1,"id":"b","type":"function","function":{"name":"tool_call","arguments":"{\"name\":\"cronjob_manage\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		denied := 0
		for _, msg := range req.Messages {
			if msg.Role == "tool" && strings.Contains(fmt.Sprint(msg.Content), "does not exist. Available tools:") {
				denied++
			}
		}
		if denied != 2 {
			t.Errorf("denied %d fabricated calls", denied)
		}
		io.WriteString(w, `data: {"choices":[{"delta":{"content":"done"}}]}`+"\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	setMockEndpoint(t, srv.URL)
	j, err := cron.NewStore(h).Create(cron.CreateOpts{Prompt: "job without tools", Schedule: "in 15m", EnabledToolsets: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if rc, out, se := run("cron", "run", j.ID); rc != 0 || calls != 2 {
		t.Fatalf("rc=%d messages=%d out=%q err=%q", rc, calls, out, se)
	}
}
