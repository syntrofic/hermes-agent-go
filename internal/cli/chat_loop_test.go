package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/store"
	"golang.org/x/term"
)

func TestChatConversationFollowsSession(t *testing.T) {
	dir := oneshotHome(t)
	t.Chdir(dir)
	var mu sync.Mutex
	var calls [][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Messages []chatcompletions.Message }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Error(err)
		}
		var history []string
		for _, m := range in.Messages {
			if m.Role != "system" {
				history = append(history, m.Content)
			}
		}
		mu.Lock()
		calls = append(calls, history)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	setMockEndpoint(t, srv.URL)
	code, out, stderr := runWithStdin("alpha\n/title Chat A\nbeta\n/history\n/new now\ngamma\n/resume Chat A\ndelta\n/quit\nignored\n", "chat")
	if code != 0 || stderr != "" || !strings.Contains(out, "alpha") || !strings.Contains(out, "Goodbye!") {
		t.Fatalf("code=%d out=%q stderr=%q", code, out, stderr)
	}
	mu.Lock()
	defer mu.Unlock()
	want := [][]string{{"alpha"}, {"alpha", "ok", "beta"}, {"gamma"}, {"alpha", "ok", "beta", "ok", "delta"}}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("requests %#v want %#v\n%s", calls, want, out)
	}
	db, err := store.OpenReadOnly(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var first, second, leases int
	if err = db.SQL.QueryRow("SELECT (SELECT message_count FROM sessions WHERE title='Chat A'),(SELECT message_count FROM sessions WHERE title IS NULL),(SELECT COUNT(*) FROM session_turn_leases)").Scan(&first, &second, &leases); err != nil {
		t.Fatal(err)
	}
	if first != 6 || second != 2 || leases != 0 {
		t.Fatalf("messages %d/%d leases %d", first, second, leases)
	}
}

func TestChatBareQuitStopsInput(t *testing.T) {
	dir := oneshotHome(t)
	code, out, stderr := runWithStdin("/version\n/quit\nnot a command\n")
	if code != 0 || stderr != "" || !strings.Contains(out, "Hermes Agent") || !strings.Contains(out, "Goodbye!") {
		t.Fatalf("exit=%d %q %q", code, out, stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "state.db")); !os.IsNotExist(err) {
		t.Fatalf("slash-only chat should not create a session: %v", err)
	}
}

// Check completion, history recall and restoration across real raw/cooked transitions.
func TestChatTerminalPTY(t *testing.T) {
	if os.Getenv("HERMES_TEST_CHAT_TTY") == "1" {
		fd := int(os.Stdin.Fd())
		before, err := term.GetState(fd)
		if err != nil {
			t.Fatal(err)
		}
		if rc := Run(nil, os.Stdout, os.Stderr); rc != 0 {
			t.Fatal(rc)
		}
		after, err := term.GetState(fd)
		if err != nil {
			t.Fatal(err)
		}
		if err = term.Restore(fd, before); err != nil {
			t.Fatal(err)
		}
		normalized, err := term.GetState(fd)
		if err != nil || *normalized != *after {
			t.Fatal("terminal settings changed", err)
		}
		return
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	p, err := proc.Start(ctx, proc.Cmd{Argv: []string{os.Args[0], "-test.run=^TestChatTerminalPTY$"}, PTY: true, Rows: 24, Cols: 100, Env: []string{"HERMES_TEST_CHAT_TTY=1", "HERMES_HOME=" + filepath.Join(dir, ".hermes"), "HOME=" + dir, "PATH=/usr/bin:/bin", "TERM=xterm-256color", "NO_COLOR=1"}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.PTY.Close()
	var output bytes.Buffer
	sent := 0
	commands := []string{"/vers\t\r", "\x1b[A\r", "/new\r", "n\r", "/quit\r"}
	for {
		buf := make([]byte, 4096)
		n, err := p.Stdout.Read(buf)
		output.Write(buf[:n])
		if sent < len(commands) && strings.Count(output.String(), "\x1b[?2004h") > sent {
			if _, e := io.WriteString(p.Stdin, commands[sent]); e != nil {
				t.Fatal(e)
			}
			sent++
		}
		if err != nil {
			break
		}
	}
	if code, err := p.Wait(); code != 0 || err != nil || sent != len(commands) || strings.Count(output.String(), "Install directory:") != 2 || !strings.Contains(output.String(), "Cancelled.") || !strings.Contains(output.String(), "Goodbye!") {
		t.Fatalf("exit %d err %v sent %d output %q", code, err, sent, output.String())
	}
}

func TestChatTabCompletion(t *testing.T) {
	line, pos, ok := completeChatCommand("/vers", 5, '\t')
	if !ok || line != "/version " || pos != len(line) {
		t.Fatalf("completion: %q %d %v", line, pos, ok)
	}
	if _, _, ok := completeChatCommand("plain", 5, '\t'); ok {
		t.Fatal("plain prose was completed")
	}
}

func TestSlashPromptTurns(t *testing.T) {
	dir := oneshotHome(t)
	t.Chdir(dir)
	if err := os.WriteFile("AGENTS.md", []byte("Project-specific notes"), 0600); err != nil {
		t.Fatal(err)
	}
	requests := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Messages []chatcompletions.Message }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || len(in.Messages) == 0 {
			t.Error(err)
			return
		}
		requests <- in.Messages[len(in.Messages)-1].Content
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	setMockEndpoint(t, srv.URL)
	for _, args := range [][]string{{"chat"}, {"chat", "-q", "/plan final task"}} {
		code, out, stderr := runWithStdin("/plan next task\n/learn a procedure\n/init custom build steps\n/quit\n", args...)
		if code != 0 || stderr != "" || !strings.Contains(out, "ok") {
			t.Fatalf("exit=%d, %q, %q", code, out, stderr)
		}
	}
	if len(requests) != 4 {
		t.Fatalf("expected 4 turns, got %d", len(requests))
	}
	for i, token := range []string{"next task", "a procedure", "custom build steps", "final task"} {
		query := <-requests
		if !strings.Contains(query, token) || len(query) < 1000 || i == 2 && !strings.Contains(query, "Project-specific notes") {
			t.Errorf("turn %d did not expand %q", i, token)
		}
	}
}

func TestChatBranchAndRewind(t *testing.T) {
	dir := oneshotHome(t)
	t.Chdir(dir)
	var mu sync.Mutex
	var calls [][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Messages []chatcompletions.Message }
		if e := json.NewDecoder(r.Body).Decode(&in); e != nil {
			t.Error(e)
			return
		}
		var user []string
		for _, m := range in.Messages {
			if m.Role == "user" {
				user = append(user, m.Content)
			}
		}
		mu.Lock()
		calls = append(calls, user)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	setMockEndpoint(t, srv.URL)
	input := "/branch\n/rewind\nalpha\n/title Original\nbeta\n/branch --here Other\ngamma\n/rewind 2\n/cancel\n/rewind 3\nreplacement\n/rewind fork 2\nindependent\n/resume Original\ndelta\n/quit\n"
	code, out, stderr := runWithStdin(input, "chat")
	if code != 0 || stderr != "" {
		t.Fatalf("exit=%d out=%q stderr=%q", code, out, stderr)
	}
	for _, snippet := range []string{"No conversation to branch", "No earlier prompts", "Branched session \"Other\" (2 user messages)", "Rewind cancelled", "Rewound to prompt 3", "Forked before prompt 2"} {
		if !strings.Contains(out, snippet) {
			t.Errorf("%q missing from %q", snippet, out)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	expected := [][]string{{"alpha"}, {"alpha", "beta"}, {"alpha", "beta", "gamma"}, {"alpha", "beta", "replacement"}, {"alpha", "independent"}, {"alpha", "beta", "delta"}}
	if !reflect.DeepEqual(calls, expected) {
		t.Fatalf("got %v, want %v", calls, expected)
	}
}

func TestRewindPrefillControlCharacters(t *testing.T) {
	input := &editReader{}
	input.prefill("hello\r\nworld\x1b[2J\x03\x00\n/quit")
	b, err := io.ReadAll(input.pending)
	if err != nil || string(b) != "hello world[2J /quit" {
		t.Fatal(string(b), err)
	}
}
