package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestReconcileAddsMissingColumns(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE schema_version (version INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO schema_version (version) VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE sessions (id TEXT PRIMARY KEY, source TEXT NOT NULL, started_at REAL NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO sessions (id, source, started_at) VALUES ('old', 'cli', 1)`); err != nil {
		t.Fatal(err)
	}
	raw.Close()

	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	have, err := tableInfo(db.SQL, "sessions")
	if err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{"title", "pinned", "hidden", "archived", "message_count", "last_activity_at", "cwd"} {
		if !have[col] {
			t.Errorf("missing reconciled column %s", col)
		}
	}
	// existing row survived
	got, ok, err := db.GetSession("old")
	if err != nil || !ok || got.Source != "cli" {
		t.Fatalf("row lost: ok=%v err=%v %+v", ok, err, got)
	}
}

func TestEnsureLazyTables(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, name := range []string{"hosted_rooms", "delivery_obligations"} {
		ok, err := db.HasTable(name)
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			t.Errorf("%s should not exist on first open", name)
		}
	}
	if err := db.EnsureLazyTables(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"hosted_rooms", "hosted_room_events", "delivery_obligations"} {
		ok, err := db.HasTable(name)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			t.Errorf("%s missing after EnsureLazyTables", name)
		}
	}
	// idempotent
	if err := db.EnsureLazyTables(); err != nil {
		t.Fatal(err)
	}
}

func TestOpenDoesNotCreateLazyTables(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// first-run object count still 78 (excluding sqlite_ internals)
	var n int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name NOT LIKE 'sqlite_%'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 78 {
		t.Errorf("first-run objects=%d want 78 (lazy tables leaked?)", n)
	}
	_ = os.Stderr
}
