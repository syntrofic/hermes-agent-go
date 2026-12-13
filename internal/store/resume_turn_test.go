package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestResumeLookupAndGuardedAppend(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.SQL.Exec(`INSERT INTO sessions(id,source,created_source,title,cwd,git_repo_root,started_at,end_reason,parent_session_id,message_count) VALUES
		('root','cli',NULL,'Chat','/repo/sub','/repo',11,'compression',NULL,1),
		('local-tip-long-id','cli',NULL,NULL,'/repo/sub','/repo',12,NULL,'root',1),
		('newer','local','oneshot','Chat #2','/other',NULL,13,NULL,NULL,1),
		('empty','local','cli','Empty','/repo',NULL,20,NULL,NULL,0);
		INSERT INTO messages(session_id,role,content,timestamp,active,compacted,api_content) VALUES
		('local-tip-long-id','user','archived',11,0,1,NULL),
		('local-tip-long-id','user','visible',12,1,0,'api-version'),
		('newer','user','another chat',13,1,0,NULL);`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ ref, workspace, want string }{
		{"root", "", "local-tip-long-id"}, {"local-tip", "", "local-tip-long-id"}, {"Chat", "", "newer"},
		{"latest", "/repo", "local-tip-long-id"}, {"latest", "/elsewhere", "newer"}, {"Empty", "", "empty"}, {"missing", "", ""},
	} {
		row, ok, err := db.ResolveResume(tc.ref, tc.workspace, tc.ref == "latest", false)
		if err != nil || ok != (tc.want != "") || row.ID != tc.want {
			t.Fatalf("%#v: row=%v ok=%v err=%v", tc, row, ok, err)
		}
	}
	turn, err := db.BeginResumeTurn("local-tip-long-id")
	if err != nil {
		t.Fatal(err)
	}
	defer turn.Release()
	history, err := turn.History()
	if err != nil || len(history) != 1 || history[0].Content != "api-version" {
		t.Fatalf("history=%#v err=%v", history, err)
	}
	if history[0].APIContent != "api-version" {
		t.Fatalf("API sidecar %#v", history[0])
	}
	if err = turn.Renew(); err != nil {
		t.Fatal(err)
	}
	var guarded *ErrSessionWriteGuarded
	if _, err = db.BeginResumeTurn("local-tip-long-id"); !errors.As(err, &guarded) {
		t.Fatalf("second writer accepted: %v", err)
	}
	if _, err = db.DeleteSession("root"); !errors.As(err, &guarded) {
		t.Fatalf("root not guarded: %v", err)
	}
	if err = turn.Append([]Message{{Role: "user", Content: "new user", Timestamp: 14}, {Role: "assistant", ToolCalls: "bad json", Timestamp: 15}}, "model", 1); err == nil {
		t.Fatal("expected invalid call rollback")
	}
	rows, err := db.ListMessages("local-tip-long-id")
	if err != nil || len(rows) != 1 {
		t.Fatalf("partial write: %#v %v", rows, err)
	}
	_, err = db.AppendMessage(Message{SessionID: "local-tip-long-id", Role: "user", Content: "concurrent", Timestamp: 16})
	if err != nil {
		t.Fatal(err)
	}
	if err = turn.Append([]Message{{Role: "assistant", Content: "stale", Timestamp: 17}}, "model", 1); err == nil {
		t.Fatal("concurrent append not detected")
	}
	if err = turn.Release(); err != nil {
		t.Fatal(err)
	}
	if err = turn.Renew(); err == nil {
		t.Fatal("lost lease renewed")
	}
}
