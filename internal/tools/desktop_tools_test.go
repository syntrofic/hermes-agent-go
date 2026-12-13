package tools

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/redact"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

type recordingDesktop struct {
	mockDesktop
	previewAction string
	previewArgs   map[string]any
	drive         map[string]any
	annotate      map[string]any
	tour          map[string]any
	tip           map[string]any
	theme         map[string]any
	reaction      map[string]any
	tipErr        error
	themeResult   map[string]any
}

func (d *recordingDesktop) DesktopPreview(action string, args map[string]any) string {
	d.previewAction, d.previewArgs = action, args
	return officialJSON(map[string]any{"success": true})
}
func (d *recordingDesktop) DrivePreview(payload map[string]any) string {
	d.drive = payload
	return officialJSON(map[string]any{"success": true})
}
func (d *recordingDesktop) AnnotatePreview(payload map[string]any) string {
	d.annotate = payload
	return officialJSON(map[string]any{"success": true})
}
func (d *recordingDesktop) GUITour(payload map[string]any) string {
	d.tour = payload
	return officialJSON(map[string]any{"success": true})
}
func (d *recordingDesktop) ShowTip(payload map[string]any) error {
	d.tip = payload
	return d.tipErr
}
func (d *recordingDesktop) SetTheme(payload map[string]any) map[string]any {
	d.theme = payload
	if d.themeResult != nil {
		return d.themeResult
	}
	return map[string]any{"success": true}
}
func (d *recordingDesktop) ReactToMessage(payload map[string]any) error {
	d.reaction = payload
	return nil
}

func TestDesktopPreviewActionsAndValidation(t *testing.T) {
	desktop := &recordingDesktop{}
	env := Env{Desktop: desktop}
	got := DesktopPreview(map[string]any{"action": "read", "start": -2, "count": 0}, env)
	if asMap(t, got)["success"] != true || desktop.previewAction != "read" {
		t.Fatalf("read dispatch: %s", got)
	}
	if desktop.previewArgs["start"] != -2 || desktop.previewArgs["count"] != 0 {
		t.Fatalf("read args: %#v", desktop.previewArgs)
	}
	if got := DesktopPreview(map[string]any{"action": "teleport"}, env); !strings.Contains(got, "open, close, read") {
		t.Fatalf("bad action: %s", got)
	}
	if got := DesktopPreview(map[string]any{"action": "open"}, Env{}); !strings.Contains(got, "desktop app") {
		t.Fatalf("desktop-only: %s", got)
	}
}

func TestDrivePreviewOfficialValidationAndPayload(t *testing.T) {
	desktop := &recordingDesktop{}
	env := Env{Desktop: desktop}
	for _, action := range []string{"click", "hover", "type", "press"} {
		got := DrivePreview(map[string]any{"action": action, "text": "x", "key": "Enter"}, env)
		if !strings.Contains(got, "ref") {
			t.Fatalf("%s target validation: %s", action, got)
		}
	}
	if got := DrivePreview(map[string]any{"action": "type", "ref": "e1"}, env); !strings.Contains(got, "text") {
		t.Fatalf("type text validation: %s", got)
	}
	if got := DrivePreview(map[string]any{"action": "press", "ref": "e1"}, env); !strings.Contains(got, "key") {
		t.Fatalf("press key validation: %s", got)
	}
	got := DrivePreview(map[string]any{"action": "type", "ref": "e1", "text": "", "submit": true, "amount": 4.0, "max": 8.0}, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("type dispatch: %s", got)
	}
	want := map[string]any{"action": "type", "ref": "e1", "text": "", "submit": true, "amount": 4, "max": 8}
	if !reflect.DeepEqual(desktop.drive, want) {
		t.Fatalf("payload got %#v want %#v", desktop.drive, want)
	}
	got = DrivePreview(map[string]any{"action": "scroll", "amount": "lots"}, env)
	if !strings.Contains(got, "integers") {
		t.Fatalf("integer validation: %s", got)
	}
}

func TestDesktopResultJSONAndIntegerCoercion(t *testing.T) {
	desktop := &recordingDesktop{}
	env := Env{Desktop: desktop}
	DrivePreview(map[string]any{"action": "scroll", "amount": true, "max": 8.9}, env)
	if desktop.drive["amount"] != 1 || desktop.drive["max"] != 8 {
		t.Fatalf("Python int coercion: %#v", desktop.drive)
	}
	for _, tc := range []struct {
		value any
		want  int
	}{
		{"  -12  ", -12},
		{"1_024", 1024},
		{"+7", 7},
		{json.Number("4.8"), 4},
		{false, 0},
	} {
		if got, ok := PythonInt(tc.value); !ok || got != tc.want {
			t.Fatalf("PythonInt(%#v)=%d,%v want %d", tc.value, got, ok, tc.want)
		}
	}
	for _, value := range []any{"", "1.5", "12x", "", nil, []any{1}} {
		if got, ok := PythonInt(value); ok {
			t.Fatalf("PythonInt(%#v)=%d unexpectedly accepted", value, got)
		}
	}
	for _, value := range []string{"_1", "1_", "1__2", "+_1", "-1_"} {
		if got, ok := PythonInt(value); ok {
			t.Fatalf("PythonInt(%q)=%d unexpectedly accepted", value, got)
		}
	}
	if got, ok := PythonInt("١_٢٣٤"); !ok || got != 1234 {
		t.Fatalf("Unicode decimal digits: %d,%v", got, ok)
	}
	if got := gatewayPassthroughJSON("plain text"); got != `{"text": "plain text"}` {
		t.Fatalf("text passthrough: %s", got)
	}
	if got := gatewayPassthroughJSON(`{"z":1,"html":"<b>&</b>","nested":[1,true,null]}`); got != `{"z": 1, "html": "<b>&</b>", "nested": [1, true, null]}` {
		t.Fatalf("JSON passthrough: %s", got)
	}
	if got := gatewayPassthroughJSON(`{"ok":true} trailing`); got != `{"text": "{\"ok\":true} trailing"}` {
		t.Fatalf("trailing garbage passthrough: %s", got)
	}
}

func TestAnnotatePreviewWireActions(t *testing.T) {
	desktop := &recordingDesktop{}
	env := Env{Desktop: desktop}
	got := AnnotatePreview(map[string]any{"action": "add", "ref": "e4", "label": "cheapest"}, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("add: %s", got)
	}
	want := map[string]any{"action": "pin", "ref": "e4", "text": "cheapest"}
	if !reflect.DeepEqual(desktop.annotate, want) {
		t.Fatalf("add payload %#v", desktop.annotate)
	}
	AnnotatePreview(map[string]any{"action": "clear", "ref": "e4", "selector": "a"}, env)
	if !reflect.DeepEqual(desktop.annotate, map[string]any{"action": "unpin"}) {
		t.Fatalf("clear payload %#v", desktop.annotate)
	}
	AnnotatePreview(map[string]any{"action": "remove", "selector": "a"}, env)
	if !reflect.DeepEqual(desktop.annotate, map[string]any{"action": "unpin", "selector": "a"}) {
		t.Fatalf("remove payload %#v", desktop.annotate)
	}
	if got := AnnotatePreview(map[string]any{"action": "add"}, env); !strings.Contains(got, "ref") {
		t.Fatalf("target validation: %s", got)
	}
}

func TestGUITourOfficialValidationAndPayload(t *testing.T) {
	desktop := &recordingDesktop{}
	env := Env{Desktop: desktop}
	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"action": "dance"}, "action must be one of"},
		{map[string]any{"action": "targets", "surface": "hologram"}, "surface must be one of"},
		{map[string]any{"action": "show", "selector": "#a", "side": "diagonal"}, "side must be one of"},
		{map[string]any{"action": "show"}, "show needs"},
		{map[string]any{"action": "start", "surface": "preview"}, "surface='app'"},
		{map[string]any{"action": "start", "steps": []any{}}, "non-empty steps"},
		{map[string]any{"action": "start", "steps": []any{map[string]any{"selector": "#a"}, "nope"}}, "steps[1] must be an object"},
		{map[string]any{"action": "start", "steps": []any{map[string]any{"selector": "#a"}, map[string]any{}}}, "steps[1] needs"},
		{map[string]any{"action": "start", "preset": "medium"}, "preset must be one of"},
		{map[string]any{"action": "start", "preset": "quick", "steps": []any{map[string]any{"text": "hi"}}}, "not both"},
	} {
		if got := GUITour(tc.args, env); !strings.Contains(got, tc.want) {
			t.Fatalf("%#v got %s want %q", tc.args, got, tc.want)
		}
	}
	got := GUITour(map[string]any{"action": "start", "preset": "quick"}, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("tour dispatch: %s", got)
	}
	if !reflect.DeepEqual(desktop.tour, map[string]any{"action": "start", "surface": "app", "preset": "quick"}) {
		t.Fatalf("tour payload %#v", desktop.tour)
	}
}

func TestShowTipPayloadAndFailures(t *testing.T) {
	desktop := &recordingDesktop{}
	env := Env{Desktop: desktop}
	got := ShowTip(map[string]any{"text": "  The model name is a button  ", "selector": "  #model  "}, env)
	if asMap(t, got)["selector"] != "#model" {
		t.Fatalf("tip: %s", got)
	}
	want := map[string]any{"selector": "#model", "text": "The model name is a button"}
	if !reflect.DeepEqual(desktop.tip, want) {
		t.Fatalf("tip payload %#v", desktop.tip)
	}
	ShowTip(map[string]any{"text": "Type here", "selector": "#composer", "title": "Composer", "side": "top"}, env)
	want = map[string]any{"selector": "#composer", "text": "Type here", "title": "Composer", "side": "top"}
	if !reflect.DeepEqual(desktop.tip, want) {
		t.Fatalf("tip full payload %#v", desktop.tip)
	}
	desktop.tipErr = os.ErrPermission
	if got := ShowTip(map[string]any{"text": "Hi", "selector": "#a"}, env); !strings.Contains(got, "Failed to show the tip") {
		t.Fatalf("tip failure: %s", got)
	}
}

func TestSetThemeValidationAndRendererResult(t *testing.T) {
	desktop := &recordingDesktop{themeResult: map[string]any{"success": false, "error": "Unknown layout", "available": []string{"sidebar-left"}}}
	env := Env{Desktop: desktop}
	got := SetTheme(map[string]any{"layout": " cockpit ", "accent": "#8A2BE2"}, env)
	if asMap(t, got)["success"] != false || !strings.Contains(got, "Unknown layout") {
		t.Fatalf("renderer result: %s", got)
	}
	if !reflect.DeepEqual(desktop.theme, map[string]any{"layout": "cockpit", "accent": "#8A2BE2"}) {
		t.Fatalf("theme payload %#v", desktop.theme)
	}
	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"accent": "chartreuse"}, "available"},
		{map[string]any{"mode": "dim"}, "available"},
		{map[string]any{"picker": "size"}, "picker must be one of"},
		{map[string]any{"picker": "layout", "mode": "dark"}, "without values"},
		{map[string]any{}, "Pass at least one"},
	} {
		if got := SetTheme(tc.args, env); !strings.Contains(got, tc.want) {
			t.Fatalf("%#v got %s want %q", tc.args, got, tc.want)
		}
	}
	desktop.themeResult = map[string]any{"success": true, "picked": map[string]any{"layout": "terminal-deck"}}
	got = SetTheme(map[string]any{"picker": "layout"}, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("picker: %s", got)
	}
}

func TestPreviewResultsScrubProfileVaultValues(t *testing.T) {
	redact.RegisterProfileVaultValue("profile-a", "hunter2")
	redact.RegisterProfileVaultValue("profile-b", "other-secret")
	t.Cleanup(func() {
		redact.ClearProfileVaultValues("profile-a")
		redact.ClearProfileVaultValues("profile-b")
	})
	got := redact.RedactPreviewJSON("profile-a", `{"text":"hunter2","nested":["hunter2"]}`)
	if strings.Contains(got, "hunter2") || !strings.Contains(got, "«redacted-vault-secret»") {
		t.Fatalf("profile redaction: %s", got)
	}
	if got := redact.RedactPreviewJSON("profile-b", "hunter2"); got != "hunter2" {
		t.Fatalf("profile isolation: %s", got)
	}
}

func seedReactionSession(t *testing.T) (*store.DB, int64, int64, int64) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(store.DefaultPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.CreateSession(store.Session{ID: "chat-a", Source: "local"}); err != nil {
		t.Fatal(err)
	}
	first, err := db.AppendMessage(store.Message{SessionID: "chat-a", Role: "user", Content: "Earlier"})
	if err != nil {
		t.Fatal(err)
	}
	latest, err := db.AppendMessage(store.Message{SessionID: "chat-a", Role: "user", Content: "Latest"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(store.Session{ID: "chat-b", Source: "local"}); err != nil {
		t.Fatal(err)
	}
	foreign, err := db.AppendMessage(store.Message{SessionID: "chat-b", Role: "user", Content: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	return db, first.ID, latest.ID, foreign.ID
}

func TestReactToMessageDurableIdentityAndTapbacks(t *testing.T) {
	db, earlier, latest, foreign := seedReactionSession(t)
	dir := filepath.Dir(db.Path)
	desktop := &recordingDesktop{}
	env := Env{TaskID: "chat-a", HermesHome: dir, Desktop: desktop}
	got := ReactToMessage(map[string]any{"emoji": "👍"}, env)
	if asMap(t, got)["row_id"] != float64(latest) {
		t.Fatalf("latest reaction: %s", got)
	}
	got = ReactToMessage(map[string]any{"emoji": "❤️", "messages_back": 1}, env)
	if asMap(t, got)["row_id"] != float64(earlier) {
		t.Fatalf("earlier reaction: %s", got)
	}
	if got := ReactToMessage(map[string]any{"emoji": "👍", "message_row_id": float64(foreign)}, env); !strings.Contains(got, "not part") {
		t.Fatalf("foreign reaction: %s", got)
	}
	got = ReactToMessage(map[string]any{"emoji": "", "message_row_id": float64(earlier)}, env)
	if !strings.Contains(got, `"reactions": []`) {
		t.Fatalf("clear reaction: %s", got)
	}
	var metadata sql.NullString
	if err := db.SQL.QueryRow(`SELECT display_metadata FROM messages WHERE id=?`, earlier).Scan(&metadata); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(metadata.String, "reactions") || metadata.String != "" {
		t.Fatalf("empty metadata: %q", metadata.String)
	}
	if desktop.reaction == nil || desktop.reaction["row_id"] != earlier {
		t.Fatalf("reaction event: %#v", desktop.reaction)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(got), &decoded); err != nil || decoded["success"] != true {
		t.Fatalf("reaction result: %s", got)
	}
}

func TestReactionStorePreservesAuthorsAndContent(t *testing.T) {
	db, earlier, _, _ := seedReactionSession(t)
	reactions, found, err := db.SetMessageReaction("chat-a", earlier, "❤️", "user", timeNow())
	if err != nil || !found || len(reactions) != 1 {
		t.Fatalf("user reaction: %#v %v %v", reactions, found, err)
	}
	reactions, found, err = db.SetMessageReaction("chat-a", earlier, "🔥", "agent", timeNow())
	if err != nil || !found || len(reactions) != 2 {
		t.Fatalf("agent reaction: %#v %v %v", reactions, found, err)
	}
	reactions, _, err = db.SetMessageReaction("chat-a", earlier, "", "user", timeNow())
	if err != nil || len(reactions) != 1 || reactions[0].Author != "agent" {
		t.Fatalf("independent clear: %#v %v", reactions, err)
	}
	reactions, _, err = db.SetMessageReaction("chat-a", earlier, "🔥", "agent", timeNow())
	if err != nil || len(reactions) != 0 {
		t.Fatalf("same emoji clears: %#v %v", reactions, err)
	}
	rows, err := db.ListMessages("chat-a")
	if err != nil || rows[0].Content != "Earlier" {
		t.Fatalf("content changed: %#v %v", rows, err)
	}
}

func timeNow() time.Time { return time.Unix(1234, 0) }
