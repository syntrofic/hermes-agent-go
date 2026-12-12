package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

const claudeTranscript = `{"type":"summary","summary":"Summary"}
not json
{"type":"user","isSidechain":true,"message":{"role":"user","content":"skip"}}
{"type":"user","message":{"role":"user","content":"<system-reminder>skip"}}
{"type":"user","message":{"role":"user","content":[{"type":"text","text":"hello"},{"type":"image"}]}}
{"type":"user","message":{"role":"user","content":"again"}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"mock"},{"type":"text","text":"done"}]}}`
const codexTranscript = `{"type":"session_meta","payload":{"id":"foreign","cwd":"/does-not-exist"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":"<environment_context>skip"}}
{"type":"response_item","payload":{"type":"function_call","name":"demo"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"again"}]}}`

func TestSessionsImportOffline(t *testing.T) {
	root := fixtureHome(t)
	t.Cleanup(func() { gatewayattach.StopLiveOwner(root) })
	t.Setenv("HERMES_TUI_GATEWAY_URL", "")
	t.Setenv("CODEX_HOME", root)
	t.Setenv("CLAUDE_CONFIG_DIR", root)
	for name, data := range map[string]string{"projects/local/claude.jsonl": claudeTranscript, "sessions/deep/rollout-1.jsonl": codexTranscript} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, "projects/local/claude.jsonl"), filepath.Join(root, "sessions/rollout-escape.jsonl")); err != nil {
		t.Fatal(err)
	}
	if code, so, se := run("sessions", "import"); code != 0 || se != "" || !strings.Contains(so, "[Claude Code] Summary  [2 turns]") || !strings.Contains(so, "[Codex CLI] again  (does-not-exist)  [3 turns]") || strings.Contains(so, "   3.") {
		t.Fatalf("picker: %d %q %q", code, so, se)
	}
	if code, so, se := run("--resume", "@codex", "-z", "/history"); code != 1 || se != "" || !strings.Contains(so, "Non-interactive terminal") || strings.Contains(so, "[Claude Code]") {
		t.Fatalf("foreign resume %d %q %q", code, so, se)
	}
	for _, item := range []struct {
		path, want string
		count      int
	}{
		{"projects/local/claude.jsonl", "hello\n\n[image]\n\nagain|[ran tool: mock]\n\ndone", 2},
		{"sessions/deep/rollout-1.jsonl", "(imported conversation begins with an assistant reply)|[ran tool: demo]\n\ndone|again", 3},
	} {
		code, so, se := run("sessions", "import", filepath.Join(root, item.path))
		id := regexp.MustCompile(`\d{8}_\d{6}_[0-9a-f]{6}`).FindString(so)
		if code != 0 || se != "" || id == "" || strings.Count(so, id) != 2 {
			t.Fatalf("import: %d %q %q", code, so, se)
		}
		reader, err := store.OpenReadOnly(store.DefaultPath(root))
		if err != nil {
			t.Fatal(err)
		}
		var got, title string
		var count int
		err = reader.SQL.QueryRow(`SELECT group_concat(content,'|' ORDER BY m.id),s.message_count,s.title FROM messages m JOIN sessions s ON s.id=m.session_id WHERE m.session_id=?`, id).Scan(&got, &count, &title)
		reader.Close()
		if err != nil || got != item.want || count != item.count || !strings.HasPrefix(title, "Imported from ") {
			t.Fatalf("got %q %d %q err=%v", got, count, title, err)
		}
	}
	t.Setenv("HERMES_TUI_GATEWAY_URL", "broken")
	if code, so, _ := run("sessions", "import", filepath.Join(root, "projects/local/claude.jsonl")); code != 1 || !strings.Contains(so, "no local fallback") {
		t.Fatalf("invalid endpoint: %d %q", code, so)
	}
}

type sessionCall struct {
	ID     int
	Method string
	Params map[string]any
}

func TestSessionsOwnerMutations(t *testing.T) {
	root := fixtureHome(t)
	path := store.DefaultPath(root)
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.SQL.Exec(`UPDATE sessions SET session_key='foreign';
      INSERT INTO sessions(id,source,started_at,user_id,profile_name) VALUES
      ('accepted','cli',1,NULL,NULL),('refused','desktop',2,'nous:example',NULL),('mobile-user','mobile',3,'basic:admin',NULL),
      ('foreign','gui',4,'uid:not-owner',NULL),('wrong','tui',5,NULL,'work'),('bot','discord',6,NULL,NULL),('owned','cli',7,NULL,NULL);
      INSERT INTO state_meta(key,value) VALUES('gateway.local_policy.v1:owned','{}')`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var calls []sessionCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		socket, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer socket.CloseNow()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		for {
			_, data, err := socket.Read(ctx)
			if err != nil {
				return
			}
			var call sessionCall
			if err = json.Unmarshal(data, &call); err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			calls = append(calls, call)
			mu.Unlock()
			frame := map[string]any{"id": call.ID, "jsonrpc": "2.0"}
			switch call.Method {
			case "session.resume":
				id := call.Params["session_id"]
				if id == "title" || id == "refused" {
					frame["error"] = map[string]any{"message": "not_found"}
				} else {
					frame["result"] = map[string]any{"session_id": "canonical", "subscription_id": "subscription", "pending": []any{
						map[string]any{"admission_id": "skip", "status": "queued"},
						map[string]any{"admission_id": "a", "status": "unknown", "execution_generation": 7},
						map[string]any{"admission_id": "b", "status": "unknown", "execution_generation": 8},
					}}
				}
			case "session.mutate":
				frame["result"] = map[string]any{"revision": 13}
			case "session.detach", "prompt.resolve_unknown":
				frame["result"] = map[string]any{}
			default:
				t.Errorf("unexpected method %s", call.Method)
				return
			}
			reply, _ := json.Marshal(frame)
			socket.Write(ctx, websocket.MessageText, []byte(`{"method":"event"}`))
			if socket.Write(ctx, websocket.MessageText, reply) != nil {
				return
			}
		}
	}))
	defer srv.Close()
	t.Setenv("HERMES_TUI_GATEWAY_URL", "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/ws")
	if code, so, se := run("sessions", "adopt", "--dry-run"); code != 0 || se != "" || so != "3 pre-gateway chat(s) to adopt (1 cli, 1 desktop, 1 mobile).\nDry run: nothing was adopted.\n" {
		t.Fatalf("dry run: %d %q %q", code, so, se)
	}
	if code, so, se := run("sessions", "adopt"); code != 0 || se != "" || !strings.Contains(so, "Adopted 2 chat(s).\nSkipped 1: not_found (not adoptable here (another identity or profile owns it)).") {
		t.Fatalf("adopt: %d %q %q", code, so, se)
	}
	if code, so, se := run("sessions", "discard", "title"); code != 2 || so != "" || !strings.Contains(se, "pass --yes") {
		t.Fatalf("unattended: %d %q %q", code, so, se)
	}
	if code, so, se := run("sessions", "discard", "title", "--yes", "--admission", "a", "--admission", "skip"); code != 1 || so != "" || !strings.Contains(se, "session: skip") {
		t.Fatalf("invalid: %d %q %q", code, so, se)
	}
	if code, so, se := run("sessions", "discard", "title", "--yes", "--admission", "b"); code != 0 || so != "Discarded b\n" || se != "" {
		t.Fatalf("discard: %d %q %q", code, so, se)
	}
	file := filepath.Join(root, "foreign.jsonl")
	if err = os.WriteFile(file, []byte(claudeTranscript), 0600); err != nil {
		t.Fatal(err)
	}
	if code, so, se := run("sessions", "import", "--from", "claude", file); code != 0 || !strings.Contains(so, "Imported Claude Code") || se != "" {
		t.Fatalf("import: %d %q %q", code, so, se)
	}
	mu.Lock()
	defer mu.Unlock()
	totals := map[string]int{}
	for _, call := range calls {
		totals[call.Method]++
		p := call.Params
		switch call.Method {
		case "session.detach":
			if p["session_id"] != "canonical" || p["subscription_id"] != "subscription" {
				t.Fatalf("detach: %v", p)
			}
		case "prompt.resolve_unknown":
			if p["session_id"] != "canonical" || p["execution_generation"] != float64(8) || p["admission_id"] != "b" {
				t.Fatalf("generation: %v", p)
			}
		case "session.mutate":
			switch p["operation"] {
			case "import":
				if p["expected_revision"] != float64(0) || !strings.Contains(fmt.Sprint(p["payload"]), "[ran tool: mock]") {
					t.Fatalf("import receipt: %v", p)
				}
			case "rename":
				if p["expected_revision"] != float64(13) || !strings.Contains(fmt.Sprint(p["payload"]), "Imported from Claude Code: hello") {
					t.Fatalf("rename: %v", p)
				}
			default:
				t.Fatalf("unexpected mutation %v", p)
			}
		}
	}
	if totals["session.detach"] != 2 || totals["prompt.resolve_unknown"] != 1 || totals["session.mutate"] != 2 {
		t.Fatalf("RPC count %v", totals)
	}
}
