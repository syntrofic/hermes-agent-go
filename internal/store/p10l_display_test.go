package store

import (
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"
)

func TestPythonDisplayIdentityMatchesOfficial(t *testing.T) {
	cases := []struct {
		name string
		key  displayKey
		repr string
		sha  string
	}{
		{
			name: "plain_user",
			key:  displayKey{Role: "user", Content: "please ship it", Timestamp: 1.0},
			repr: "('user', 'please ship it', 1.0, None, None, None)",
			sha:  "d1fc0d285df2eca311b00689d048a08e19c79f0e4675d5d13cddfc268dfac1a5",
		},
		{
			name: "user_ts_101",
			key:  displayKey{Role: "user", Content: "please ship it", Timestamp: 101.0},
			repr: "('user', 'please ship it', 101.0, None, None, None)",
			sha:  "4a957696d5539f64f40dd465809fa426103915d6c62b6d1692a95dcfa9b2f105",
		},
		{
			name: "stable_tool",
			key: displayKey{
				Role: "assistant", Timestamp: 3.0, ToolCallID: "t1",
				ToolName: "fixture_tool", StableCallIDs: []string{"t1"}, Stable: true,
			},
			repr: "('assistant', None, 3.0, 't1', ('t1',), 'fixture_tool')",
			sha:  "5fe5a9c37a0f2876630c0f2e55c91db502b0599e7c9a68fcc3a9ebf8412ffc43",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := pythonRepr(c.key.asTuple())
			if got != c.repr {
				t.Fatalf("repr %q want %q", got, c.repr)
			}
			if hex.EncodeToString(displayIdentity(c.key)) != c.sha {
				t.Fatalf("sha %s want %s", hex.EncodeToString(displayIdentity(c.key)), c.sha)
			}
		})
	}
}

func openP10lDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func insertP10lSession(t *testing.T, db *DB, id string) {
	t.Helper()
	if _, err := db.SQL.Exec(`INSERT INTO sessions (id, source, title, started_at, message_count, archived, hidden)
		VALUES (?, 'acp', 'T', 100, 0, 0, 0)`, id); err != nil {
		t.Fatal(err)
	}
}

func TestDisplayDedupesHandoffLiveView(t *testing.T) {
	db := openP10lDB(t)
	insertP10lSession(t, db, "s-handoff")
	carrier := officialHandoffPrefixes[0] + "\nsummary body\n" + summaryEndMarker + "\nplease ship it"
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted, _compressed_summary)
		VALUES (?, 'user', ?, 1.0, 0, 1, 1)`, "s-handoff", carrier); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted)
		VALUES (?, 'user', 'please ship it', 1.0, 1, 0)`, "s-handoff"); err != nil {
		t.Fatal(err)
	}
	msgs, err := db.ListDisplayMessages("s-handoff")
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 {
		t.Fatalf("want 1 live view, got %d %#v", len(msgs), msgs)
	}
	if !msgs[0].Active || msgs[0].Content != "please ship it" {
		t.Fatalf("representative should be the live copy %#v", msgs[0])
	}
}

func TestDisplayFoldsInflightRestatement(t *testing.T) {
	db := openP10lDB(t)
	insertP10lSession(t, db, "s-restate")
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, message_uid)
		VALUES (?, 'user', 'do the work', 1.0, 1, 'uid-req-1')`, "s-restate"); err != nil {
		t.Fatal(err)
	}
	restated := inflightTaskReplayHeader + "\ndo the work"
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, message_uid, display_metadata)
		VALUES (?, 'user', ?, 2.0, 1, 'uid-req-1', ?)`, "s-restate", restated, `{"compaction_inflight_task_restatement":true}`); err != nil {
		t.Fatal(err)
	}
	msgs, err := db.ListDisplayMessages("s-restate")
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 {
		t.Fatalf("want 1 folded request, got %d %#v", len(msgs), msgs)
	}
	// Official prefers the live row then the newest, so the restatement is the
	// representative; display projection strips the frame ("as typed").
	if !strings.Contains(msgs[0].Content, "do the work") {
		t.Fatalf("missing request text, got %q", msgs[0].Content)
	}
	if WithoutReplayFrame(msgs[0].Content) != "do the work" {
		t.Fatalf("projected typography %q", WithoutReplayFrame(msgs[0].Content))
	}
}

func TestEnsureDisplayOrderPersistsOfficialIdentity(t *testing.T) {
	db := openP10lDB(t)
	insertP10lSession(t, db, "s-ident")
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active)
		VALUES (?, 'user', 'please ship it', 1.0, 1)`, "s-ident"); err != nil {
		t.Fatal(err)
	}
	msgs, err := db.ListDisplayMessages("s-ident")
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 {
		t.Fatal(msgs)
	}
	want := "d1fc0d285df2eca311b00689d048a08e19c79f0e4675d5d13cddfc268dfac1a5"
	if hex.EncodeToString(msgs[0].DisplayIdentity) != want {
		t.Fatalf("identity %s want %s", hex.EncodeToString(msgs[0].DisplayIdentity), want)
	}
	if !msgs[0].HasDisplayOrder || msgs[0].DisplayOrder != msgs[0].ID {
		t.Fatalf("display_order %+v", msgs[0])
	}
	var stored []byte
	var order int64
	if err := db.SQL.QueryRow(`SELECT display_identity, display_order FROM messages WHERE id = ?`, msgs[0].ID).Scan(&stored, &order); err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(stored) != want || order != msgs[0].ID {
		t.Fatalf("persisted identity/order mismatch")
	}

	// Idempotent: a second pass does not rewrite a matching slot.
	if err := db.EnsureDisplayOrder("s-ident"); err != nil {
		t.Fatal(err)
	}
	var stored2 []byte
	var order2 int64
	if err := db.SQL.QueryRow(`SELECT display_identity, display_order FROM messages WHERE id = ?`, msgs[0].ID).Scan(&stored2, &order2); err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(stored2) != want || order2 != order {
		t.Fatalf("second pass drifted identity")
	}
}

func TestEnsureDisplayOrderSkipsReadOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	insertP10lSession(t, db, "s-ro")
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active)
		VALUES (?, 'user', 'please ship it', 1.0, 1)`, "s-ro"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	msgs, err := ro.ListDisplayMessages("s-ro")
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].Content != "please ship it" {
		t.Fatalf("%#v", msgs)
	}
	var ident []byte
	if err := ro.SQL.QueryRow(`SELECT display_identity FROM messages WHERE session_id = ?`, "s-ro").Scan(&ident); err != nil {
		t.Fatal(err)
	}
	if len(ident) != 0 {
		t.Fatalf("read-only catalog must not persist display_identity")
	}
}
