package acp

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestSessionLoadDedupesHandoffLiveView(t *testing.T) {
	home := p10cHome(t)
	db := openFixture(t, home)
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	insertSession(t, db, "acp-handoff", "acp", "", "Handoff", proj, 100, 200, 0)
	carrier := store.OfficialHandoffPrefix() + "\nsummary body\n" + store.OfficialSummaryEndMarker() + "\nplease ship it"
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted, _compressed_summary)
		VALUES (?, 'user', ?, 1.0, 0, 1, 1)`, "acp-handoff", carrier); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active)
		VALUES (?, 'user', 'please ship it', 1.0, 1)`, "acp-handoff"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	updates := collectUpdates(t, loadSession(t, home, "acp-handoff", proj))
	if len(updates) != 1 {
		t.Fatalf("want one live user chunk, got %d %#v", len(updates), updates)
	}
	assertTextUpdate(t, updates[0], "user_message_chunk", "please ship it", nil)
}

func TestSessionLoadFoldsInflightRestatement(t *testing.T) {
	home := p10cHome(t)
	db := openFixture(t, home)
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	insertSession(t, db, "acp-restate", "acp", "", "Restate", proj, 100, 200, 0)
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, message_uid)
		VALUES (?, 'user', 'do the work', 1.0, 1, 'uid-req-1')`, "acp-restate"); err != nil {
		t.Fatal(err)
	}
	restated := store.OfficialInflightReplayHeader() + "\ndo the work"
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, message_uid, display_metadata)
		VALUES (?, 'user', ?, 2.0, 1, 'uid-req-1', ?)`, "acp-restate", restated, `{"compaction_inflight_task_restatement":true}`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	updates := collectUpdates(t, loadSession(t, home, "acp-restate", proj))
	if len(updates) != 1 {
		t.Fatalf("want one folded request, got %d %#v", len(updates), updates)
	}
	assertTextUpdate(t, updates[0], "user_message_chunk", "do the work", nil)

	db2, err := store.OpenReadOnly(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	var ident []byte
	if err := db2.SQL.QueryRow(`SELECT display_identity FROM messages WHERE session_id = ? AND content = 'do the work'`, "acp-restate").Scan(&ident); err != nil {
		t.Fatal(err)
	}
	if len(ident) != 32 {
		t.Fatalf("load should persist display_identity, got len=%d %s", len(ident), hex.EncodeToString(ident))
	}
}
