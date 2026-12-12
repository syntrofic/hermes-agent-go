package tuigateway

import (
	"github.com/syntrofic/hermes-agent-go/internal/store"
	"os"
	"path/filepath"
	"testing"
)

func TestSessionMetadataPersistence(t *testing.T) {
	base, other := setupToolsHome(t)
	t.Cleanup(resetLiveSessions)
	call := func(method string, p ownerParams) ownerParams {
		t.Helper()
		return ownerRPC(t, Conn{}, "session."+method, p, "")
	}
	original := call("create", ownerParams{"source": "tui", "cwd": base})
	sid, key := original["session_id"].(string), original["stored_session_id"].(string)
	openDB := func(dir string) *store.DB {
		db, err := store.Open(store.DefaultPath(dir))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	db, alt := openDB(base), openDB(other)
	if _, err := alt.CreateSession(store.Session{ID: key, Source: "tui", Title: "untouched"}); err != nil {
		t.Fatal(err)
	}
	call("archive", ownerParams{"session_id": sid})
	call("set_hidden", ownerParams{"session_id": sid, "hidden": true})
	if _, found, e := db.LookupSession(key); e != nil || found {
		t.Fatal("visibility created an empty session", e)
	}
	if got := call("title", ownerParams{"session_id": sid, "title": "Fixture"}); got["pending"] != false || got["title"] != "Fixture" {
		t.Fatal(got)
	}
	check := func(d *store.DB, want string, h, a int) {
		t.Helper()
		var title string
		var hidden, archived int
		if err := d.SQL.QueryRow("SELECT title,hidden,archived FROM sessions WHERE id=?", key).Scan(&title, &hidden, &archived); err != nil || title != want || hidden != h || archived != a {
			t.Fatalf("got %q hidden=%d archived=%d err=%v", title, hidden, archived, err)
		}
	}
	check(db, "Fixture", 1, 1)
	check(alt, "untouched", 0, 0)
	call("close", ownerParams{"session_id": sid})
	short := key[:len(key)-3]
	call("archive", ownerParams{"session_key": short, "archived": false})
	call("set_hidden", ownerParams{"session_id": short, "hidden": false})
	check(db, "Fixture", 0, 0)
	if _, err := db.SQL.Exec("UPDATE sessions SET git_branch='main', git_repo_root='stale' WHERE id=?", key); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(base, "new workspace")
	if err := os.MkdirAll(dest, 0700); err != nil {
		t.Fatal(err)
	}
	got := call("workspace.move", ownerParams{"session_key": key, "cwd": dest})
	if got["cwd"] != dest || got["git_repo_root"] != "" || got["branch"] != "" {
		t.Fatal(got)
	}
	var actual string
	if err := db.SQL.QueryRow("SELECT cwd FROM sessions WHERE id=? AND git_repo_root IS NULL AND git_branch IS NULL", key).Scan(&actual); err != nil || actual != dest {
		t.Fatal(actual, err)
	}
	call("archive", ownerParams{"session_id": key, "profile": "worker"})
	check(db, "Fixture", 0, 0)
	check(alt, "untouched", 0, 1)
	if _, err := db.AppendMessage(store.Message{SessionID: key, Role: "user", Content: "message"}); err != nil {
		t.Fatal(err)
	}
	if r := call("delete", ownerParams{"session_id": key}); r["deleted"] != key {
		t.Fatal(r)
	}
	if _, exists, err := db.LookupSession(key); err != nil || exists {
		t.Fatal("removed", exists, err)
	}
	if rows, err := db.ListMessages(key); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	check(alt, "untouched", 0, 1)
}
