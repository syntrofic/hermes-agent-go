package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestResumeCLIUsesHistoryAndPersistsOnlyNewMessages(t *testing.T) {
	dir := oneshotHome(t)
	t.Chdir(dir)
	db, err := store.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.SQL.Exec(`INSERT INTO sessions(id,source,title,started_at,message_count) VALUES('sid','cli','Chat title',123,3);
		INSERT INTO messages(session_id,role,content,timestamp,tool_calls,tool_call_id,tool_name) VALUES
		('sid','user','previous',124,NULL,NULL,NULL),
		('sid','assistant','',125,'[{"id":"old","type":"function","function":{"name":"memory","arguments":"{}"}}]',NULL,NULL),
		('sid','tool','stored result',126,NULL,'old','memory');`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var requests [][]chatcompletions.Message
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages []chatcompletions.Message }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		mu.Lock()
		requests = append(requests, req.Messages)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"mock answer\"}}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	setMockEndpoint(t, srv.URL)
	for _, args := range [][]string{{"--resume", "sid", "-z", "first"}, {"chat", "--resume", "Chat title", "-q", "second"}, {"-r", "latest", "-z", "third"}} {
		if code, so, se := run(args...); code != 0 || so != "mock answer\n" || se != "" {
			t.Fatalf("%q: code=%d stdout=%q stderr=%q", args, code, so, se)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 3 {
		t.Fatalf("got %d calls", len(requests))
	}
	for i, msgs := range requests {
		if len(msgs) != 5+2*i || msgs[0].Role != "system" || msgs[1].Content != "previous" || len(msgs[2].ToolCalls) != 1 || msgs[2].ToolCalls[0].ID != "old" || msgs[3].ToolCallID != "old" || msgs[3].Content != "stored result" {
			t.Fatalf("request %d malformed (%d messages)", i, len(msgs))
		}
	}
	reader, err := store.OpenReadOnly(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var sessions, messages, leases, calls int
	if err := reader.SQL.QueryRow(`SELECT (SELECT count(*) FROM sessions),(SELECT count(*) FROM messages),
		(SELECT count(*) FROM session_turn_leases),(SELECT api_call_count FROM sessions WHERE id='sid')`).Scan(&sessions, &messages, &leases, &calls); err != nil {
		t.Fatal(err)
	}
	if sessions != 1 || messages != 9 || leases != 0 || calls != 3 {
		t.Errorf("sessions=%d messages=%d leases=%d calls=%d", sessions, messages, leases, calls)
	}
}

func TestResumeCLIWorkspaceAndMiss(t *testing.T) {
	dir := fixtureHome(t)
	for _, key := range []string{"ZELLIJ_PANE_ID", "TMUX_PANE", "KITTY_WINDOW_ID", "WEZTERM_PANE", "TERM_SESSION_ID", "WT_SESSION"} {
		t.Setenv(key, "")
	}
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.SQL.Exec("UPDATE sessions SET cwd=?,git_repo_root=NULL WHERE id='sess-alpha'", workspace)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.Getwd()
	runStdin = strings.NewReader("/history\n/quit\n")
	defer func() { runStdin = nil }()
	code, so, se := run("--resume", "latest", "--in", workspace)
	if code != 0 || se != "" || !strings.Contains(so, "Hello from alpha") {
		t.Fatalf("history: %d %q %q", code, so, se)
	}
	if after, _ := os.Getwd(); after != before {
		t.Fatalf("cwd changed: %q", after)
	}
	if code, so, se = run("--resume", "missing", "-z", "/history"); code != 1 || !strings.Contains(se, "Session not found: missing") {
		t.Fatalf("missing: %d %q %q", code, so, se)
	}
	if code, so, se = run("-c", "Alpha chat", "--no-restore-cwd", "-z", "/history"); code != 0 || se != "" || !strings.Contains(so, "Hello from alpha") {
		t.Fatalf("title: %d %q %q", code, so, se)
	}
}
