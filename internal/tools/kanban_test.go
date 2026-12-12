package tools

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	kb "github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func boardHome(t *testing.T) Env {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, ".hermes")
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HERMES_PROFILE_NAME", "default")
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "HERMES_KANBAN_") || strings.HasPrefix(k, "HERMES_SESSION_") {
			t.Setenv(k, "")
		}
	}
	t.Setenv("HERMES_DELEGATED_CHILD_CONTEXT", "")
	t.Setenv("HERMES_KANBAN_HOME", home)
	return Env{Home: root, HermesHome: home, ValidNames: Names()}
}

func normalizedBoardValue(v any, names map[string]string) any {
	switch x := v.(type) {
	case []any:
		for i, item := range x {
			x[i] = normalizedBoardValue(item, names)
		}
	case map[string]any:
		for k, item := range x {
			switch k {
			case "created_at", "completed_at", "started_at", "ended_at":
				if n, ok := item.(float64); ok && n > 0 {
					x[k] = "<TIME>"
				}
			default:
				x[k] = normalizedBoardValue(item, names)
			}
		}
	case string:
		for old, alias := range names {
			x = strings.ReplaceAll(x, old, alias)
		}
		return x
	}
	return v
}

func TestKanbanToolsMatchOfficial(t *testing.T) {
	env := boardHome(t)
	if _, err := kb.CreateBoard("other", kb.MetaPatch{}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../testdata/golden/oracle/kanban_tools.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Save string
		Args       json.RawMessage
		Result     any
	}
	if err = json.Unmarshal(raw, &cases); err != nil || len(cases) != 52 {
		t.Fatalf("cases: %d %v", len(cases), err)
	}
	names := map[string]string{env.HermesHome: "<ROOT>"}
	for i, tc := range cases {
		args := string(tc.Args)
		for id, alias := range names {
			args = strings.ReplaceAll(args, alias, id)
		}
		got := Dispatch(tc.Name, args, env)
		var v any
		if err := json.Unmarshal([]byte(got), &v); err != nil {
			t.Fatalf("%d %s: %s", i, tc.Name, got)
		}
		if tc.Save != "" {
			id, _ := v.(map[string]any)["task_id"].(string)
			if id == "" {
				t.Fatalf("%d %s: %s", i, tc.Name, got)
			}
			names[id] = tc.Save
		}
		if normalized := normalizedBoardValue(v, names); !reflect.DeepEqual(normalized, tc.Result) {
			t.Errorf("step %d %s %s\n got: %v\nwant: %v", i, tc.Name, tc.Args, normalized, tc.Result)
		}
	}
}

func TestBoardOwnershipAndIsolation(t *testing.T) {
	env := boardHome(t)
	name := "kanban_create"
	args := `{"title":"x","assignee":"worker"}`
	hidden := env
	hidden.ValidNames = nil
	if !strings.Contains(Dispatch(name, args, hidden), "does not exist") {
		t.Fatal("unlisted mutation allowed")
	}
	child := env
	child.DelegateDepth = 1
	if !strings.Contains(Dispatch(name, args, child), "not Kanban run owners") {
		t.Fatal("child mutation allowed")
	}
	if _, err := os.Stat(kb.DBPath("")); !os.IsNotExist(err) {
		t.Fatal("refused tool created a database")
	}
	db, _, err := kb.OpenRW("")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	id, err := kb.CreateTask(db, kb.CreateOpts{Title: "x", Assignee: optBoardText("worker")})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := kb.ClaimTask(db, id, 10, "mine"); !ok || err != nil {
		t.Fatal("claim", err)
	}
	run := kb.TaskRunID(db, id)
	if run == nil {
		t.Fatal("missing run")
	}
	t.Setenv("HERMES_KANBAN_TASK", id)
	t.Setenv("HERMES_KANBAN_DB", kb.DBPath(""))
	t.Setenv("HERMES_KANBAN_CLAIM_LOCK", "mine")
	if !strings.Contains(Dispatch("kanban_list", "{}", env), "orchestrator-only") {
		t.Fatal("worker listed tasks")
	}
	if !strings.Contains(Dispatch("kanban_complete", `{"summary":"x"}`, env), "cannot prove ownership") {
		t.Fatal("unbound worker")
	}
	if !strings.Contains(Dispatch("kanban_block", `{"task_id":"other","reason":"x"}`, env), "scoped to task") {
		t.Fatal("foreign mutation")
	}
	cron := env
	cron.NonDispatcher = true
	if !strings.Contains(Dispatch("kanban_complete", fmt.Sprintf(`{"task_id":%q,"summary":"no"}`, id), cron), "inherited") {
		t.Fatal("non-worker hijacked run")
	}
	t.Setenv("HERMES_KANBAN_RUN_ID", fmt.Sprint(*run+1))
	if !strings.Contains(Dispatch("kanban_heartbeat", `{"board":"other"}`, env), "could not heartbeat") {
		t.Fatal("stale heartbeat")
	}
	t.Setenv("HERMES_KANBAN_RUN_ID", fmt.Sprint(*run))
	if got := Dispatch("kanban_heartbeat", `{"board":"other","note":"continuing"}`, env); !strings.Contains(got, `"ok": true`) {
		t.Fatal(got)
	}
	var expires, runExpires int64
	if err := db.QueryRow("SELECT t.claim_expires,r.claim_expires FROM tasks t JOIN task_runs r ON r.id=t.current_run_id WHERE t.id=?", id).Scan(&expires, &runExpires); err != nil || expires != runExpires {
		t.Fatalf("claim mismatch %v", err)
	}
	if _, err := os.Stat(kb.DBPath("other")); !os.IsNotExist(err) {
		t.Fatal("cross-board access")
	}
}

func TestKanbanURLRedirectAndSize(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			http.Redirect(w, r, "/end", 302)
		case "/blocked":
			http.Redirect(w, r, "http://127.0.0.1/private", 301)
		case "/cycle":
			http.Redirect(w, r, "/cycle", 302)
		default:
			w.Header().Set("Content-Type", "text/plain; charset=UTF-8")
			fmt.Fprint(w, "abcd")
		}
	}))
	defer srv.Close()
	client := srv.Client()
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	permit := func(s string) bool { return strings.HasPrefix(s, srv.URL+"/") }
	data, ct, err := readBoardURL(srv.URL+"/start", 4, client, permit)
	if err != nil || string(data) != "abcd" || ct != "text/plain" {
		t.Fatal(data, ct, err)
	}
	for p, why := range map[string]string{"end": "exceeds", "cycle": "too many", "blocked": "SSRF"} {
		if _, _, err := readBoardURL(srv.URL+"/"+p, 3, client, permit); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", p, err)
		}
	}
	if _, _, err := fetchBoardAttachment(srv.URL, 100); err == nil {
		t.Fatal("loopback allowed")
	}
}

func TestBoardNotificationTarget(t *testing.T) {
	env := boardHome(t)
	t.Setenv("HERMES_SESSION_PLATFORM", "telegram")
	t.Setenv("HERMES_SESSION_CHAT_ID", "local-test")
	t.Setenv("HERMES_SESSION_THREAD_ID", "12")
	t.Setenv("HERMES_SESSION_CHAT_TYPE", "private")
	t.Setenv("HERMES_SESSION_MESSAGE_ID", "142")
	args := `{"title":"example","assignee":"builder"}`
	raw := Dispatch("kanban_create", args, env)
	if !strings.Contains(raw, `"subscribed": true`) {
		t.Fatal(raw)
	}
	db, _, err := kb.OpenRW("")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	subs, err := kb.ListNotifySubs(db, nil)
	if err != nil || len(subs) != 1 || subs[0].DeliveryMetadata["direct_messages_topic_id"] != "12" || subs[0].DeliveryMetadata["telegram_reply_to_message_id"] != "142" {
		t.Fatalf("%v %v", subs, err)
	}
	if err := os.WriteFile(filepath.Join(env.HermesHome, "config.yaml"), []byte("kanban:\n  auto_subscribe_on_create: false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := Dispatch("kanban_create", args, env); !strings.Contains(got, `"subscribed": false`) {
		t.Fatal(got)
	}
}
