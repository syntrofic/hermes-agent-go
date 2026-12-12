package tuigateway

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

type ownerParams = map[string]any

func ownerRPC(t *testing.T, c Conn, method string, params ownerParams, reason string) ownerParams {
	t.Helper()
	data, err := json.Marshal(ownerParams{"jsonrpc": "2.0", "method": method, "params": params, "id": 1})
	if err != nil {
		t.Fatal(err)
	}
	r := c.HandleLine(string(data)).(rpcResponse)
	if reason != "" {
		if r.Error == nil || r.Error.Message != reason {
			t.Fatalf("%s refused as %+v, want %s", method, r.Error, reason)
		}
		return nil
	}
	if r.Error != nil {
		t.Fatalf("%s failed %+v", method, r.Error)
	}
	return r.Result.(ownerParams)
}

func TestAuthorityImportOwnership(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("HOME", dir)
	start := func(instance string) Conn {
		a, err := NewAuthority(context.Background(), dir, instance)
		if err != nil {
			t.Fatal(err)
		}
		return Conn{Authority: a}
	}
	c := start("first")
	defer func() { c.Authority.Close() }()
	db, err := store.Open(store.DefaultPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.SQL.Exec(`INSERT INTO sessions(id,source,started_at,user_id) VALUES('foreign','cli',1,'uid:another'),('old','cli',2,NULL)`); err != nil {
		t.Fatal(err)
	}
	create := ownerParams{"request_id": "req1", "source": "cli", "client_env": ownerParams{"TOKEN": "private-test"}, "api_key": "sensitive-test", "cwd": dir}
	created := ownerRPC(t, c, "session.create", create, "")["session_id"].(string)
	var count int
	if err = db.SQL.QueryRow("SELECT count(*) FROM state_meta WHERE value LIKE '%private-test%' OR value LIKE '%sensitive-test%'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("secret persisted %v %d", err, count)
	}
	ownerRPC(t, c, "session.resume", ownerParams{"session_id": "foreign"}, "not_found")
	ownerRPC(t, c, "session.resume", ownerParams{"session_id": "old", "profile": "different"}, "profile_mismatch")
	reader := Conn{Authority: c.Authority, OwnerCapabilities: map[string]bool{"session:read": true}}
	ownerRPC(t, reader, "session.resume", ownerParams{"session_id": "old"}, "permission_denied")
	ownerRPC(t, c, "session.resume", ownerParams{"session_id": "old"}, "")
	ownerRPC(t, reader, "session.resume", ownerParams{"session_id": "old"}, "")
	mutation := func(id, request, operation string, rev int, payload ownerParams) ownerParams {
		return ownerParams{"session_id": id, "request_id": request, "operation": operation, "expected_revision": rev, "payload": payload}
	}
	items := []any{
		ownerParams{"id": "imported", "source": "cli", "parent_session_id": "foreign", "messages": []any{
			ownerParams{"role": "user", "content": "begin"},
			ownerParams{"role": "assistant", "content": "end", "active": 0, "compacted": 1},
		}},
		ownerParams{"id": "child", "source": "cli", "parent_session_id": "imported"},
		ownerParams{"id": "foreign", "source": "tui"},
	}
	payload := mutation("imported", "import-1", "import", 0, ownerParams{"sessions": items})
	ownerRPC(t, reader, "session.mutate", payload, "permission_denied")
	result := ownerRPC(t, c, "session.mutate", payload, "")
	if result["imported"] != 2 || result["skipped"] != 1 || result["detached"] != 1 || result["revision"] != int64(1) {
		t.Fatal(result)
	}
	if err = db.SQL.QueryRow("SELECT count(*) FROM sessions WHERE (id='imported' AND parent_session_id IS NULL AND message_count=1) OR (id='child' AND parent_session_id='imported')").Scan(&count); err != nil || count != 2 {
		t.Fatalf("links %d %v", count, err)
	}
	ownerRPC(t, c, "session.mutate", mutation("imported", "wrong", "rename", 0, ownerParams{"title": "never"}), "revision_conflict")
	ownerRPC(t, c, "session.mutate", mutation("imported", "import-1", "rename", 1, ownerParams{"title": "never"}), "admission_conflict")
	rename := mutation("imported", "edit", "rename", 1, ownerParams{"title": "A title"})
	r := ownerRPC(t, c, "session.mutate", rename, "")
	if r["title"] != "A title" || r["revision"] != int64(2) {
		t.Fatal(r)
	}
	ownerRPC(t, c, "session.mutate", mutation("imported", "archive", "sidebar", 2, ownerParams{"hidden": true, "unread": true}), "")
	ownerRPC(t, c, "session.mutate", mutation("imported", "archive2", "archive", 3, ownerParams{"archived": true}), "")
	ownerRPC(t, c, "session.mutate", mutation("rollback", "bad", "import", 0, ownerParams{"sessions": []any{
		ownerParams{"id": "rollback", "source": "cli"}, ownerParams{"id": "malformed", "source": "cli", "messages": []any{ownerParams{"role": nil}}},
	}}), "invalid_params")
	if _, ok, err := db.LookupSession("rollback"); err != nil || ok {
		t.Fatal("partial import")
	}
	ownerRPC(t, c, "session.resume", ownerParams{"session_id": "imported"}, "")
	stale := c
	c = start("second")
	ownerRPC(t, stale, "session.mutate", rename, "stale_epoch")
	stale.Authority.Close()
	if key := ownerRPC(t, c, "session.create", create, "")["session_id"]; key != created {
		t.Fatalf("new id %v after retry", key)
	}
	if replay := ownerRPC(t, c, "session.mutate", rename, ""); replay["title"] != "A title" {
		t.Fatal(replay)
	}
	after := ownerRPC(t, c, "session.resume", ownerParams{"session_id": "imported"}, "")
	if after["revision"] != int64(4) {
		t.Fatal(after)
	}
	if _, err = db.SQL.Exec("UPDATE state_meta SET value=json_set(value,'$.principal_id','uid:other') WHERE key='gateway.local_policy.v1:imported'"); err != nil {
		t.Fatal(err)
	}
	ownerRPC(t, c, "session.resume", ownerParams{"session_id": "imported"}, "not_found")
	ownerRPC(t, c, "session.mutate", mutation("imported", "no-rights", "rename", 4, ownerParams{"title": "blocked"}), "not_found")
}

func TestAuthorityUnknownResolution(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("HOME", dir)
	a, err := NewAuthority(context.Background(), dir, "unknown")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	c := Conn{Authority: a}
	key := ownerRPC(t, c, "session.create", ownerParams{"request_id": "lost", "source": "cli"}, "")["session_id"].(string)
	db, err := store.Open(store.DefaultPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.SQL.Exec(`INSERT INTO messages(session_id,role,content,timestamp) VALUES(?,'user','unsettled',1234)`, key); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"lost", "next", "foreign"} {
		status, principal := "unknown", authorityPrincipal()
		if id == "next" {
			status = "queued"
		}
		if id == "foreign" {
			principal = "uid:other"
		}
		if _, err = db.SQL.Exec(`INSERT INTO session_admissions(admission_id,request_id,principal_id,target_session_id,lineage_json,payload_json,payload_digest,intent,status,generation,owner_epoch)
           VALUES(?,?,?,?, '[]','{}','test','queue',?,9,1)`, id, id, principal, key, status); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := ownerRPC(t, c, "session.resume", ownerParams{"session_id": key}, "")
	if len(snapshot["pending"].([]any)) != 2 {
		t.Fatal(snapshot["pending"])
	}
	params := ownerParams{"session_id": key, "admission_id": "lost", "execution_generation": 9}
	ownerRPC(t, Conn{Authority: a, OwnerCapabilities: map[string]bool{"session:read": true}}, "prompt.resolve_unknown", params, "permission_denied")
	ownerRPC(t, Conn{Authority: a, peer: &ownerPeer{}}, "prompt.resolve_unknown", params, "not_attached")
	params["execution_generation"] = 11
	ownerRPC(t, c, "prompt.resolve_unknown", params, "stale_generation")
	params["execution_generation"] = 9
	params["admission_id"] = "foreign"
	ownerRPC(t, c, "prompt.resolve_unknown", params, "admission_not_found")
	params["admission_id"] = "lost"
	if _, err = db.SQL.Exec(`CREATE TRIGGER fail_closer BEFORE INSERT ON messages WHEN new.display_kind='failed_turn' BEGIN SELECT RAISE(ABORT,'boundary failed');END`); err != nil {
		t.Fatal(err)
	}
	ownerRPC(t, c, "prompt.resolve_unknown", params, "storage_unavailable")
	if row, err := db.GatewayReceipt(key, authorityPrincipal(), "lost"); err != nil || row.Status != "unknown" {
		t.Fatalf("lost atomicity %+v %v", row, err)
	}
	if _, err = db.SQL.Exec("DROP TRIGGER fail_closer"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		r := ownerRPC(t, c, "prompt.resolve_unknown", params, "")
		if r["status"] != "terminal" || r["outcome"] != "interrupted" {
			t.Fatal(r)
		}
	}
	msgs, err := db.ListMessages(key)
	if err != nil || len(msgs) != 2 || !strings.Contains(msgs[1].Content, "verify their effects") {
		t.Fatalf("%v %v", msgs, err)
	}
	if r, err := db.GatewayReceipt(key, authorityPrincipal(), "next"); err != nil || r.Status != "queued" {
		t.Fatalf("queued follower %+v %v", r, err)
	}
	if os.Getenv("HERMES_HOME") != dir {
		t.Fatal("test isolation")
	}
}
