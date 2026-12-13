package tools

import (
	"strings"
	"testing"
)

func TestTodoListWriteReadMerge(t *testing.T) {
	env := Env{State: NewSessionState()}
	got := TodoList(map[string]any{"todos": []any{
		map[string]any{"id": "a", "content": "First", "status": "pending"},
		map[string]any{"id": "b", "content": "Second", "status": "in_progress"},
	}}, env)
	m := asMap(t, got)
	if m["revision"] != float64(1) {
		t.Fatalf("%s", got)
	}
	got = TodoList(map[string]any{}, env)
	todos := asMap(t, got)["todos"].([]any)
	if len(todos) != 2 {
		t.Fatalf("%s", got)
	}
	got = TodoList(map[string]any{"merge": true, "todos": []any{
		map[string]any{"id": "a", "status": "completed"},
	}}, env)
	todos = asMap(t, got)["todos"].([]any)
	first := todos[0].(map[string]any)
	if first["status"] != "completed" || first["content"] != "First" {
		t.Fatalf("%v", first)
	}
}

func TestClarifyWithCallback(t *testing.T) {
	env := Env{Clarify: func(qs []map[string]any) (ClarifyReply, error) {
		return ClarifyReply{Answers: map[string]any{"q0": "yes"}, Outcome: "answered"}, nil
	}}
	got := Clarify(map[string]any{"questions": []any{
		map[string]any{"question": "Proceed?", "choices": []any{"yes", "no"}},
	}}, env)
	m := asMap(t, got)
	if m["outcome"] != "answered" {
		t.Fatalf("%s", got)
	}
	got = Clarify(map[string]any{"questions": []any{map[string]any{"question": "Hi?"}}}, Env{})
	if asMap(t, got)["error"] != clarifyUnavailable {
		t.Fatalf("%s", got)
	}
}

type mockDesktop struct{}

func (mockDesktop) CloseTerminal(pid string) string {
	return officialJSON(map[string]any{"success": true, "process_id": pid})
}
func (mockDesktop) ReadTerminal(start, count *int) string {
	return officialJSON(map[string]any{"text": "TESTONLY-term", "total_lines": 1})
}
func (mockDesktop) FocusPane(pane string) string {
	return officialJSON(map[string]any{"success": true, "pane": pane})
}
func (mockDesktop) ReadWindowBelow(start, count *int) string {
	return officialJSON(map[string]any{"text": "TESTONLY-below"})
}

func (mockDesktop) DesktopPreview(action string, args map[string]any) string {
	return officialJSON(map[string]any{"success": true, "action": action})
}
func (mockDesktop) DrivePreview(payload map[string]any) string {
	return officialJSON(map[string]any{"success": true})
}
func (mockDesktop) AnnotatePreview(payload map[string]any) string {
	return officialJSON(map[string]any{"success": true})
}
func (mockDesktop) GUITour(payload map[string]any) string {
	return officialJSON(map[string]any{"success": true})
}
func (mockDesktop) ShowTip(payload map[string]any) error { return nil }
func (mockDesktop) SetTheme(payload map[string]any) map[string]any {
	return map[string]any{"success": true}
}
func (mockDesktop) ReactToMessage(payload map[string]any) error { return nil }
func (mockDesktop) DesktopEnabled(string, bool) bool            { return true }

func TestDesktopUITools(t *testing.T) {
	env := Env{}
	if !strings.Contains(asMap(t, CloseTerminal(map[string]any{"process_id": "p1"}, env))["error"].(string), "desktop app") {
		t.Fatal("close unavailable")
	}
	env.Desktop = mockDesktop{}
	got := CloseTerminal(map[string]any{"process_id": "proc_1"}, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("%s", got)
	}
	got = FocusPane(map[string]any{"pane": "terminal"}, env)
	if asMap(t, got)["pane"] != "terminal" {
		t.Fatalf("%s", got)
	}
	got = FocusPane(map[string]any{"pane": "nope"}, env)
	if !strings.Contains(asMap(t, got)["error"].(string), "pane must be one of") {
		t.Fatalf("%s", got)
	}
	got = ReadTerminal(map[string]any{}, env)
	if asMap(t, got)["text"] != "TESTONLY-term" {
		t.Fatalf("%s", got)
	}
	got = ReadWindowBelow(map[string]any{}, env)
	if asMap(t, got)["text"] != "TESTONLY-below" {
		t.Fatalf("%s", got)
	}
	if Dispatch("todo_list", `{}`, Env{State: NewSessionState()}) == "" {
		t.Fatal("dispatch empty")
	}
}
