package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

type kbFixture struct {
	*testing.T
	s *Server
}

func newKBFixture(t *testing.T) kbFixture {
	t.Helper()
	for _, key := range []string{"HERMES_KANBAN_BOARD", "HERMES_KANBAN_DB", "HERMES_KANBAN_WORKSPACES_ROOT", "HERMES_KANBAN_ATTACHMENTS_ROOT", "HERMES_KANBAN_SPAWN_STUB"} {
		t.Setenv(key, "")
	}
	t.Setenv("HERMES_KANBAN_HOME", t.TempDir())
	return kbFixture{t, startLoopback(t)}
}
func (f kbFixture) call(method, path, body string, status int) kbRow {
	f.Helper()
	return dashboardSessionCall(f.T, f.s, method, kanbanAPI+path, body, true, status)
}
func (f kbFixture) create(path, body string) string {
	f.Helper()
	row := f.call("POST", "/tasks"+path, body, 200)
	return row["task"].(kbRow)["id"].(string)
}

func TestDashboardKanbanTasks(t *testing.T) {
	f := newKBFixture(t)
	dashboardSessionCall(t, f.s, "POST", kanbanAPI+"/tasks", `{"title":"bad"}`, false, 401)
	f.call("GET", "/board?board=missing", "", 404)
	f.call("GET", "/board?board=..", "", 400)
	f.call("POST", "/tasks", `{"title":"bad","reasoning_effort":"bad"}`, 400)
	a := f.create("", `{"title":"parent","reasoning_effort":"High","tenant":"shared","idempotency_key":"a","goal_mode":true}`)
	if id := f.create("", `{"title":"again","idempotency_key":"a"}`); id != a {
		t.Fatal("idempotency")
	}
	b := f.create("", fmt.Sprintf(`{"title":"child","parents":["%s"]}`, a))
	f.call("PATCH", "/tasks/"+b, `{"status":"running"}`, 400)
	if res := f.call("PATCH", "/tasks/"+b, `{"status":"ready"}`, 409); !strings.Contains(fmt.Sprint(res["detail"]), a) {
		t.Fatal(res)
	}
	f.call("POST", "/tasks/"+a+"/comments", `{"body":"review"}`, 200)
	f.call("GET", "/tasks/"+a+"?run_state_type=status", "", 400)
	detail := f.call("GET", "/tasks/"+a, "", 200)
	task := detail["task"].(kbRow)
	if task["goal_mode"] != true || task["reasoning_effort"] != "high" || len(detail["comments"].([]any)) != 1 || len(detail["link_tasks"].([]any)) != 1 {
		t.Fatal(detail)
	}
	board := f.call("GET", "/board?tenant=shared", "", 200)
	if len(board["columns"].([]any)) != 8 || len(board["tenants"].([]any)) != 1 {
		t.Fatal(board)
	}
	patch := f.call("POST", "/tasks/bulk", fmt.Sprintf(`{"ids":["missing","%s"],"priority":3,"clear_reasoning_effort":true}`, a), 200)
	results := patch["results"].([]any)
	if results[0].(kbRow)["ok"] != false || results[1].(kbRow)["ok"] != true {
		t.Fatal(patch)
	}
	f.call("PATCH", "/tasks/"+a, `{"status":"done","summary":"delivered"}`, 200)
	f.call("PATCH", "/tasks/"+b, `{"status":"done","result":"OK"}`, 200)
	detail = f.call("GET", "/tasks/"+a+"?run_state_type=outcome&run_state_name=done", "", 200)
	task = detail["task"].(kbRow)
	if task["priority"] != float64(3) || task["reasoning_effort"] != nil || task["latest_summary"] != "delivered" {
		t.Fatal(task)
	}
	f.call("PATCH", "/tasks/"+a, `{"status":"todo"}`, 200)
	detail = f.call("GET", "/tasks/"+b, "", 200)
	if detail["task"].(kbRow)["status"] != "todo" || len(detail["comments"].([]any)) != 1 {
		t.Fatal(detail)
	}
	f.call("DELETE", "/links?parent_id="+a+"&child_id="+b, "", 200)
	f.call("POST", "/links", fmt.Sprintf(`{"parent_id":"%s","child_id":"%s"}`, a, b), 200)
	f.call("POST", "/tasks/"+a+"/reassign", `{"profile":"default"}`, 200)
	f.call("POST", "/tasks/"+a+"/reclaim", "{}", 409)
	f.call("POST", "/dispatch?dry_run=true&max=0", "", 200)
	for _, path := range []string{"/stats", "/diagnostics", "/assignees", "/workers/active", "/workflow", "/projects", "/tasks/" + a + "/log"} {
		f.call("GET", path, "", 200)
	}
	f.call("DELETE", "/tasks/"+b, "", 200)
	f.call("GET", "/tasks/"+b, "", 404)
	if err := os.WriteFile(filepath.Join(os.Getenv("HERMES_HOME"), "config.yaml"), []byte("plugins:\n  disabled: [kanban]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	f.call("GET", "/board", "", 404)
}
func TestDashboardKanbanBoards(t *testing.T) {
	f := newKBFixture(t)
	f.call("POST", "/boards", `{"slug":"blue","default_workdir":"relative"}`, 400)
	f.call("POST", "/boards", `{"slug":"blue","project_id":"never"}`, 400)
	f.call("POST", "/boards", `{"slug":"blue","name":"First"}`, 200)
	f.call("PATCH", "/boards/blue", `{"name":"Renamed"}`, 200)
	id := f.create("?board=blue", `{"title":"private"}`)
	f.call("GET", "/tasks/"+id, "", 404)
	f.call("POST", "/boards/blue/switch", "", 200)
	f.call("GET", "/tasks/"+id, "", 200)
	archive := f.call("POST", "/boards/blue/export", "{}", 200)
	payload, _ := json.Marshal(kbRow{"archive": archive["archive"], "switch": true})
	restored := f.call("POST", "/boards/import", string(payload), 200)
	if restored["board"] != "blue-2" || restored["current"] != "blue-2" {
		t.Fatal(restored)
	}
	f.call("GET", "/tasks/"+id, "", 200)
	f.call("DELETE", "/boards/blue", "", 200)
	f.call("GET", "/tasks/"+id+"?board=blue", "", 404)
	got := f.call("GET", "/boards?include_archived=true", "", 200)
	if len(got["boards"].([]any)) != 3 {
		t.Fatal(got)
	}
	f.call("DELETE", "/boards/blue-2?delete=true", "", 200)
}
func TestDashboardKanbanFiles(t *testing.T) {
	f := newKBFixture(t)
	id := f.create("", `{"title":"file"}`)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	content, _ := mw.CreateFormFile("file", "notes.txt")
	_, _ = content.Write([]byte("safe text"))
	mw.Close()
	base := "http://" + f.s.Addr() + kanbanAPI
	req, _ := http.NewRequest("POST", base+"/tasks/"+id+"/attachments", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set(SessionHeaderName, fixtureToken)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatal(string(data))
	}
	files := f.call("GET", "/tasks/"+id+"/attachments", "", 200)
	file := files["attachments"].([]any)[0].(kbRow)
	path := "/attachments/" + strconv.Itoa(int(file["id"].(float64)))
	req, _ = http.NewRequest("GET", base+path, nil)
	req.Header.Set(SessionHeaderName, fixtureToken)
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	data, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if string(data) != "safe text" {
		t.Fatal(string(data))
	}
	sentinel := filepath.Join(t.TempDir(), "sentinel")
	if err = os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	db, _, err := kanban.OpenRW("default")
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("UPDATE task_attachments SET stored_path=?", sentinel)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	f.call("GET", path, "", 404)
	f.call("DELETE", path, "", 200)
	if b, e := os.ReadFile(sentinel); e != nil || string(b) != "keep" {
		t.Fatal("deleted outside board")
	}
}
func TestDashboardKanbanEvents(t *testing.T) {
	f := newKBFixture(t)
	id := f.create("", `{"title":"stream"}`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws://"+f.s.Addr()+kanbanAPI+"/events?since=0&token="+fixtureToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	_, b, err := conn.Read(ctx)
	if err != nil || !bytes.Contains(b, []byte(id)) {
		t.Fatalf("replay %s %v", b, err)
	}
	f.call("POST", "/tasks/"+id+"/comments", `{"body":"later"}`, 200)
	_, b, err = conn.Read(ctx)
	if err != nil || !bytes.Contains(b, []byte("comment")) {
		t.Fatalf("live %s %v", b, err)
	}
}

func TestDashboardKanbanSettings(t *testing.T) {
	f := newKBFixture(t)
	cfg := filepath.Join(os.Getenv("HERMES_HOME"), "config.yaml")
	if e := os.WriteFile(cfg, []byte("dashboard:\n  kanban:\n    default_tenant: team\n    render_markdown: false\nproviders:\n  test:\n    models: [a, b]\n    api_key: NEVER_SHOW_CREDENTIAL\n"), 0600); e != nil {
		t.Fatal(e)
	}
	t.Setenv("TELEGRAM_HOME_CHANNEL", "test-room:topic")
	if got := f.call("GET", "/config", "", 200); got["default_tenant"] != "team" || got["render_markdown"] != false {
		t.Fatal(got)
	}
	result := f.call("GET", "/model-options", "", 200)
	if len(result["providers"].([]any)) == 0 || strings.Contains(fmt.Sprint(result), "NEVER_SHOW") {
		t.Fatal(result)
	}
	f.call("PUT", "/orchestration", `{"default_assignee":"missing"}`, 400)
	f.call("PUT", "/orchestration", `{"default_assignee":"default","auto_decompose":false}`, 200)
	if got := f.call("GET", "/orchestration", "", 200); got["resolved_default_assignee"] != "default" || got["auto_decompose"] != false {
		t.Fatal(got)
	}
	id := f.create("", `{"title":"notify"}`)
	path := "/tasks/" + id + "/home-subscribe/telegram"
	f.call("POST", path, "", 200)
	f.call("POST", path, "", 200)
	check := func(want bool) {
		rows := f.call("GET", "/home-channels?task_id="+id, "", 200)["home_channels"].([]any)
		for _, raw := range rows {
			h := raw.(kbRow)
			if h["platform"] == "telegram" && h["chat_id"] == "test-room" && h["thread_id"] == "topic" && h["subscribed"] == want {
				return
			}
		}
		t.Fatal("missing home subscription")
	}
	check(true)
	f.call("DELETE", path, "", 200)
	check(false)
	f.call("PATCH", "/profiles/default", `{"description":"  manual  "}`, 200)
	f.call("PATCH", "/profiles/missing", `{"description":"never"}`, 404)
	if row := f.call("GET", "/profiles", "", 200)["profiles"].([]any)[0].(kbRow); row["description"] != "manual" || row["description_auto"] != false {
		t.Fatal(row)
	}
}

func TestDashboardKanbanAuxiliary(t *testing.T) {
	f := newKBFixture(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Model     string
			MaxTokens int `json:"max_tokens"`
			Messages  []struct{ Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || len(input.Messages) != 2 {
			t.Errorf("invalid auxiliary request %v", err)
			w.WriteHeader(400)
			return
		}
		responses := map[string]string{
			"kanban_estimator":  `{"est_tokens":"2500","complexity":"m","rationale":"multi-file"}`,
			"profile_describer": `{"description":"automatic"}`,
			"triage_specifier":  `{"title":"Corrected","body":"Full text"}`,
			"kanban_decomposer": `{"fanout":false,"title":"One","body":"Scoped change"}`,
		}
		text, ok := responses[input.Model]
		if !ok || input.MaxTokens == 0 {
			t.Errorf("unknown model or missing limit %q %v", input.Model, input.MaxTokens)
			w.WriteHeader(400)
			return
		}
		reply, _ := json.Marshal(kbRow{"choices": []any{kbRow{"delta": kbRow{"content": text}}}})
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", reply)
	}))
	defer srv.Close()
	t.Setenv("CUSTOM_BASE_URL", srv.URL)
	t.Setenv("OPENAI_BASE_URL", srv.URL)
	cfg := "auxiliary:\n"
	for _, task := range []string{"kanban_estimator", "profile_describer", "triage_specifier", "kanban_decomposer"} {
		cfg += fmt.Sprintf("  %s:\n    model: %s\n    provider: custom\n    base_url: %s\n    api_key: TESTONLY-local\n", task, task, srv.URL)
	}
	if e := os.WriteFile(filepath.Join(os.Getenv("HERMES_HOME"), "config.yaml"), []byte(cfg), 0600); e != nil {
		t.Fatal(e)
	}
	if row := f.call("POST", "/estimate", "{}", 200); row["ok"] != false {
		t.Fatal(row)
	}
	if row := f.call("POST", "/estimate", `{"title":"one"}`, 200); row["est_tokens"] != float64(2500) || row["complexity"] != "M" {
		t.Fatal(row)
	}
	if row := f.call("POST", "/profiles/default/describe-auto", "{}", 200); row["description"] != "automatic" {
		t.Fatal(row)
	}
	for _, action := range []string{"specify", "decompose"} {
		id := f.create("", `{"title":"idea","triage":true}`)
		if row := f.call("POST", "/tasks/"+id+"/estimate", "", 200); row["ok"] != true {
			t.Fatal(row)
		}
		if row := f.call("POST", "/tasks/"+id+"/"+action, "{}", 200); row["ok"] != true {
			t.Fatal(row)
		}
	}
}

func TestDashboardKanbanRunFencing(t *testing.T) {
	f := newKBFixture(t)
	id := f.create("", `{"title":"work","assignee":"default"}`)
	db, _, err := kanban.OpenRW("default")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, ok, e := kanban.ClaimTask(db, id, 30, "test"); e != nil || !ok {
		t.Fatal(e)
	}
	first := kanban.TaskRunID(db, id)
	if first == nil {
		t.Fatal("missing run")
	}
	path := fmt.Sprintf("/runs/%d", *first)
	f.call("GET", path, "", 200)
	if row := f.call("GET", path+"/inspect", "", 200); row["alive"] != false || row["reason"] != "no worker_pid recorded" {
		t.Fatal(row)
	}
	f.call("POST", path+"/terminate", `{"reason":"stop"}`, 200)
	if _, ok, e := kanban.ClaimTask(db, id, 30, "test"); e != nil || !ok {
		t.Fatal(e)
	}
	f.call("POST", path+"/terminate", "{}", 409)
	if ok, e := kanban.ReclaimRun(db, id, nil, first); e != nil || ok {
		t.Fatal("stale reclaim")
	}
	if task, ok := kanban.GetTask(db, id); !ok || task.Status != "running" {
		t.Fatal(task)
	}
}
