package store

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSessionsRecoveryPhysicalLayouts(t *testing.T) {
	db := maintenanceDB(t)
	for _, kind := range pageRecoveryKinds {
		expected, err := recoveryColumns(db.SQL, kind)
		if err != nil {
			t.Fatal(err)
		}
		snapshots := historicalSchemas(kind)
		if !slices.Equal(expected, snapshots[len(snapshots)-1]) {
			t.Fatalf("schema history drift %s", kind)
		}
	}
	for version, want := range map[string]bool{"3.51.0": false, "3.50.6": false, "3.50.7": true, "3.44.6": true, "3.51.3": true, "3.52.0": true, "invalid": false} {
		if safeRecoveryVersion(version) != want {
			t.Errorf("unsafe version decision %s", version)
		}
	}
}

func TestSessionsRecoveryPageSalvage(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", root)
	t.Setenv("PATH", root)
	source := filepath.Join(root, "source.db")
	old, err := sql.Open("sqlite", source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = old.Exec("CREATE TABLE missing_schema(x)"); err != nil {
		t.Fatal(err)
	}
	old.Close()
	before, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	opts := RecoveryOptions{Source: source, Output: filepath.Join(root, "recovered.db"), AllowPartial: true, ChunkSize: 5}
	if _, err = RecoverSessions(opts); err == nil || !strings.Contains(err.Error(), "still requires readable table schemas") {
		t.Fatalf("missing shell %v", err)
	}
	fixture := filepath.Join(root, "pages.db")
	pages, err := sql.Open("sqlite", fixture)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pages.Exec(`CREATE TABLE lost_and_found(rootpgno,pgno,nfield,id,c0,c1,c2,c3,c4,c5,c6,c7,c8,c9,c10,c11,c12,c13);
        INSERT INTO lost_and_found VALUES
        (5,6,14,1,'20260520_103015_aaaaaa','cli',NULL,'model',NULL,NULL,NULL,1710000000.5,NULL,NULL,1,0,5,3),
        (6,7,9,14,NULL,'20260520_103015_aaaaaa','user','message from damaged page',NULL,NULL,NULL,1710000001.2,2,NULL,NULL,NULL,NULL,NULL),
        (6,8,9,15,NULL,'missing-parent','user','keep orphan',NULL,NULL,NULL,1710000001.4,NULL,NULL,NULL,NULL,NULL,NULL),
        (8,9,1,20,'unknown',NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL);`); err != nil {
		t.Fatal(err)
	}
	pages.Close()
	// Emulate the external shell's version probe and read-only page dump.
	// A fixture DB replaces the loader so no generated SQL executes in tests.
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then echo 3.51.3; exit 0; fi
if [ "$4" = "-readonly" ]; then echo fake; exit 0; fi
if [ "$4" = "-safe" ]; then /bin/cp "$HOME/../pages.db" "$5"; exit $?; fi
exit 1
`
	binary := filepath.Join(root, "sqlite3")
	if err = os.WriteFile(binary, []byte(strings.ReplaceAll(script, "3.51.3", "3.51.0")), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = RecoverSessions(opts); err == nil || !strings.Contains(err.Error(), "WAL-reset bug") {
		t.Fatalf("unsafe recovery shell allowed %v", err)
	}
	if err = os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	report, err := RecoverSessions(opts)
	if err != nil {
		t.Fatal(err)
	}
	if report["verified"] != true || report["partial"] != true || report["complete"] != false || report["mode"] != "lost_and_found_salvage" {
		t.Fatalf("page verification %v mapping %v", report["verification"], report["lost_and_found"])
	}
	mapping := report["lost_and_found"].(recoveryFields)
	if mapping["mapped_by_layout"] != int64(3) || mapping["unmapped_rows"] != int64(1) {
		t.Fatal(mapping)
	}
	mapped, err := offlineSQLite(opts.Output)
	if err != nil {
		t.Fatal(err)
	}
	defer mapped.Close()
	var title string
	if err = mapped.QueryRow("SELECT title FROM sessions WHERE id='missing-parent'").Scan(&title); err != nil || !strings.HasPrefix(title, "[best-effort recovered") {
		t.Fatalf("orphan lost %q %v", title, err)
	}
	var id int
	if err = mapped.QueryRow("SELECT id FROM messages WHERE content='message from damaged page'").Scan(&id); err != nil || id != 14 {
		t.Fatalf("rowid %d %v", id, err)
	}
	if after, err := os.ReadFile(source); err != nil || !bytes.Equal(before, after) {
		t.Fatal("source changed")
	}
}
