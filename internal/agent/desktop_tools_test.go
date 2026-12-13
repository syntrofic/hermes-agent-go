package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/store"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

type desktopAgentFixture struct{}

func (desktopAgentFixture) CloseTerminal(string) string                  { return `{}` }
func (desktopAgentFixture) ReadTerminal(*int, *int) string               { return `{}` }
func (desktopAgentFixture) FocusPane(string) string                      { return `{}` }
func (desktopAgentFixture) ReadWindowBelow(*int, *int) string            { return `{}` }
func (desktopAgentFixture) DesktopPreview(string, map[string]any) string { return `{}` }
func (desktopAgentFixture) DrivePreview(map[string]any) string           { return `{}` }
func (desktopAgentFixture) AnnotatePreview(map[string]any) string        { return `{}` }
func (desktopAgentFixture) GUITour(map[string]any) string                { return `{}` }
func (desktopAgentFixture) ShowTip(map[string]any) error                 { return nil }
func (desktopAgentFixture) SetTheme(map[string]any) map[string]any       { return map[string]any{} }
func (desktopAgentFixture) ReactToMessage(map[string]any) error          { return nil }
func (desktopAgentFixture) DesktopEnabled(string, bool) bool             { return true }

func TestOneshotDesktopToolSelectionAndBridge(t *testing.T) {
	profile := t.TempDir()
	t.Setenv("HOME", filepath.Join(profile, "user"))
	t.Setenv("HERMES_HOME", profile)
	t.Setenv("HERMES_DELEGATED_CHILD_CONTEXT", "")
	t.Setenv("HERMES_KANBAN_TASK", "")
	t.Setenv("HERMES_TUI_TOOLSETS", "")
	t.Setenv("OPENAI_API_KEY", "TESTONLY")
	if err := os.WriteFile(filepath.Join(profile, "config.yaml"), []byte("display:\n  in_app_tours: false\n  in_app_tips: false\n  message_reactions: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	names := oneshotToolNamesWithDesktop("", true)
	for _, required := range []string{"desktop_preview", "drive_preview", "annotate_preview", "read_terminal", "close_terminal", "read_window_below", "focus_pane", "set_theme", "react_to_message"} {
		if !nameIn(required, names) {
			t.Fatalf("desktop tool %s missing from %v", required, names)
		}
	}
	for _, hidden := range []string{"gui_tour", "show_tip", "setup_beat"} {
		if nameIn(hidden, names) {
			t.Fatalf("hidden tool %s exposed in %v", hidden, names)
		}
	}
	var requests []map[string]any
	client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		requests = append(requests, body)
		if len(requests) == 1 {
			writeSSE(w, sseTool("desktop-open", "tool_call", `{"name":"desktop_preview","arguments":{"action":"open","url":"example.com","label":"Example"}}`)...)
			return
		}
		writeSSE(w, sseText("opened", "stop"))
	})
	desktop := &capturingAgentDesktop{}
	code := RunOneshot(context.Background(), io.Discard, io.Discard, OneshotOpts{
		Query: "open example.com", Model: "mock-model", APIKey: "TESTONLY", Client: client,
		Desktop: desktop,
	})
	if code != 0 || len(requests) != 2 {
		t.Fatalf("desktop run exit=%d requests=%d", code, len(requests))
	}
	if desktop.preview == nil || desktop.preview["url"] != "example.com" {
		t.Fatalf("desktop bridge did not execute: %#v", desktop.preview)
	}
}

type capturingAgentDesktop struct {
	desktopAgentFixture
	preview map[string]any
}

func (d *capturingAgentDesktop) DesktopPreview(action string, args map[string]any) string {
	if action == "open" {
		d.preview = args
	}
	return `{"success":true}`
}

func TestDesktopReactionNotesReachOnlyOneTurn(t *testing.T) {
	profile := t.TempDir()
	t.Setenv("HERMES_HOME", profile)
	t.Setenv("HOME", filepath.Join(profile, "user"))
	if err := os.WriteFile(filepath.Join(profile, "config.yaml"), []byte("display:\n  message_reactions: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(store.DefaultPath(profile))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(store.Session{ID: "reaction-session", Source: "tui"}); err != nil {
		t.Fatal(err)
	}
	row, err := db.AppendMessage(store.Message{SessionID: "reaction-session", Role: "assistant", Content: "Use flexbox"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.SetMessageReaction("reaction-session", row.ID, "👍", "user", time.Unix(1234, 0)); err != nil {
		t.Fatal(err)
	}
	db.Close()
	var requests []map[string]any
	client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		requests = append(requests, body)
		writeSSE(w, sseText("noted", "stop"))
	})
	for i := 0; i < 2; i++ {
		var stderr bytes.Buffer
		code := RunOneshot(context.Background(), io.Discard, &stderr, OneshotOpts{
			Query: "continue", Model: "mock-model", APIKey: "TESTONLY", Client: client,
			ResumeID: "reaction-session",
		})
		if code != 0 {
			t.Fatalf("turn %d exit=%d stderr=%s", i, code, stderr.String())
		}
	}
	if len(requests) != 2 {
		t.Fatalf("requests=%d", len(requests))
	}
	firstText := requestUserText(t, requests[0])
	secondText := requestUserText(t, requests[1])
	if !strings.Contains(firstText, `[The user reacted 👍 to your message: "Use flexbox"]`) || !strings.HasSuffix(firstText, "\n\ncontinue") {
		t.Fatalf("first turn notes: %q", firstText)
	}
	if strings.Contains(secondText, "The user reacted") {
		t.Fatalf("reaction announced twice: %q", secondText)
	}
	db, err = store.Open(store.DefaultPath(profile))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.ListMessages("reaction-session")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Role == "user" && row.Content != "continue" {
			t.Fatalf("API-only reaction note reached transcript: %#v", row)
		}
	}
	var noted bool
	for _, row := range rows {
		if row.Role == "user" && strings.Contains(row.APIContent, "The user reacted") {
			noted = true
		}
	}
	if !noted {
		t.Fatal("API sidecar missing original note")
	}
}

func requestUserText(t *testing.T, request map[string]any) string {
	t.Helper()
	messages := request["messages"].([]any)
	for i := len(messages) - 1; i >= 0; i-- {
		message := messages[i].(map[string]any)
		if message["role"] == "user" {
			return message["content"].(string)
		}
	}
	t.Fatal("request has no user message")
	return ""
}

var _ tools.DesktopUI = desktopAgentFixture{}
