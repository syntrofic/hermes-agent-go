package store

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSessionsRecoverySalvage(t *testing.T) {
	db := maintenanceDB(t)
	if _, err := db.SQL.Exec(`PRAGMA foreign_keys=OFF;
        INSERT INTO sessions(id,source,started_at,model_config) VALUES('normal','cli',1710000000,'{broken');
        INSERT INTO messages(id,session_id,role,timestamp,content) VALUES
        (-3,'normal','user',1710000002,'first'),(100,'normal','assistant',9e40,'reply'),
        (1200,'lost','user',1710000001,'orphan transcript');`); err != nil {
		t.Fatal(err)
	}
	// Snapshot an uncheckpointed WAL without asking recovery to open the live DB.
	dir := t.TempDir()
	src := filepath.Join(dir, "source.db")
	if err := snapshotFamily(db.Path, src); err != nil {
		t.Fatal(err)
	}
	db.Close()
	wal, err := os.ReadFile(src + "-wal")
	if err != nil || len(wal) == 0 {
		t.Fatalf("missing source WAL %v", err)
	}
	opts := RecoveryOptions{Source: src, Output: filepath.Join(dir, "out.db"), WorkDir: t.TempDir(), ChunkSize: 1, AllowPartial: true}
	report, err := RecoverSessions(opts)
	if err != nil {
		t.Fatal(err)
	}
	if report["verified"] != true || report["partial"] != true || report["complete"] != false || report["source_unchanged"] != true {
		t.Fatalf("verification %+v", report["verification"])
	}
	if n := report["copy"].(map[string]recoveryFields)["messages"]["range_queries"]; n != 1 {
		t.Fatalf("healthy pages required %v range scans", n)
	}
	if fresh, err := os.ReadFile(src + "-wal"); err != nil || !bytes.Equal(fresh, wal) {
		t.Fatalf("source WAL changed %v", err)
	}
	out, err := offlineSQLite(opts.Output)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	var title, config string
	var when float64
	if err = out.QueryRow(`SELECT title,(SELECT model_config FROM sessions WHERE id='normal'),(SELECT timestamp FROM messages WHERE id=100) FROM sessions WHERE id='lost'`).Scan(&title, &config, &when); err != nil || !strings.HasPrefix(title, "[recovered ") || config != "{}" || when != 1710000002 {
		t.Fatalf("repaired fields %q %q %.1f %v", title, config, when, err)
	}
	var hits int
	if err = out.QueryRow("SELECT count(*) FROM messages_fts WHERE messages_fts MATCH 'orphan'").Scan(&hits); err != nil || hits != 1 {
		t.Fatalf("rebuilt index %d %v", hits, err)
	}
}

func TestSessionsRecoverySafety(t *testing.T) {
	db := maintenanceDB(t)
	db.Close()
	home := t.TempDir()
	opts := RecoveryOptions{Source: db.Path, Output: filepath.Join(home, "state.db"), ChunkSize: 3}
	lock, err := lockRecoveryHome(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = RecoverSessions(opts); err == nil || !strings.Contains(err.Error(), "gateway") {
		t.Fatalf("reservation ignored %v", err)
	}
	lock.Close()
	if err := os.Symlink(db.Path, opts.Output+"-wal"); err != nil {
		t.Fatal(err)
	}
	if _, err = RecoverSessions(opts); err == nil || !strings.Contains(err.Error(), "overwrite") {
		t.Fatalf("journal sidecar ignored %v", err)
	}
	if _, err := os.Stat(opts.Output); !os.IsNotExist(err) {
		t.Fatal("unexpected database created")
	}
	alias := filepath.Join(home, "alias")
	if err := os.Symlink(filepath.Dir(db.Path), alias); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{opts.Output, opts.Output + "-journal", filepath.Join(alias, "state.db-shm"), db.Path + "-wal"} {
		if _, err := ValidateRecoveryReport(name, db.Path, opts.Output); err == nil {
			t.Fatalf("unsafe report destination %s", name)
		}
	}
}
