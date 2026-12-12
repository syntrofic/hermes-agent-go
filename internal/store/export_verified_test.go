package store

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestVerifiedExportDeletionFences(t *testing.T) {
	for _, tc := range []struct {
		name, drift string
	}{
		{"success", ""},
		{"empty", ""},
		{"tampered", ""},
		{"missing", ""},
		{"guarded", `INSERT INTO compression_locks(session_id,holder,acquired_at,expires_at) VALUES ('child','holder',1,4102444800)`},
		{"changed", `UPDATE messages SET content='replacement' WHERE session_id='child'`},
		{"metadata", `UPDATE messages SET platform_message_id='updated' WHERE session_id='owner'`},
		{"lineage", `INSERT INTO messages(session_id,role,content,timestamp) VALUES('tip','assistant','a later message',17)`},
		{"delegate", `INSERT INTO sessions(id,source,started_at,parent_session_id,model_config)
			VALUES('new','tool',18,'child','{"_delegate_from":"child"}')`},
		{"rollback", `CREATE TRIGGER reject_removal BEFORE DELETE ON sessions WHEN old.id='child'
			BEGIN SELECT RAISE(ABORT, 'fixture refusal'); END;`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			db, err := Open(filepath.Join(dir, "state.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			_, err = db.SQL.Exec(`INSERT INTO sessions(id,source,started_at,parent_session_id,model_config,end_reason) VALUES
				('owner','cli',10,NULL,NULL,'compression'),
				('tip','cli',11,'owner',NULL,NULL),
				('child','tool',12,'owner','{"_delegate_from":"owner"}',NULL),
				('grandchild','tool',13,'child','{"_delegate_from":"child"}',NULL),
				('fork','cli',14,'owner','{"_branched_from":"owner"}',NULL);
				INSERT INTO messages(session_id,role,content,timestamp) VALUES
				('owner','user','DB_PASSWORD=TESTONLY-secret-value',10),
				('tip','assistant','answer',11),
				('child','user','child task',12);`)
			if err != nil {
				t.Fatal(err)
			}
			targets, err := db.ExportDeleteTargets("owner")
			if err != nil || !slices.Equal(targets, []string{"owner", "child", "grandchild"}) {
				t.Fatalf("targets=%v err=%v", targets, err)
			}
			var items []*MarkdownExport
			for _, id := range targets {
				item, err := db.ExportMarkdown(id, MarkdownOptions{OutputDir: dir, Format: "md", Logical: id == "owner", Redact: true})
				if err != nil || item == nil {
					t.Fatalf("export %q: %v", id, err)
				}
				if why := item.Verify(); why != "" {
					t.Fatal(why)
				}
				items = append(items, item)
			}
			text, err := os.ReadFile(items[0].Path)
			if err != nil || strings.Contains(string(text), "TESTONLY-secret-value") || !strings.Contains(string(text), "Compression segment: tip") {
				t.Fatalf("redacted lineage: %s, %v", text, err)
			}
			switch tc.name {
			case "empty":
				items = nil
			case "tampered":
				err = os.WriteFile(items[0].Path, append(text, '!'), 0o600)
			case "missing":
				err = os.Remove(items[1].Path)
			default:
				if tc.drift != "" {
					_, err = db.SQL.Exec(tc.drift)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			removed, err := db.DeleteVerifiedExports("owner", items)
			switch tc.name {
			case "success":
				if err != nil || !slices.Equal(removed, targets) {
					t.Fatalf("deleted %v: %v", removed, err)
				}
			case "guarded":
				var guarded *ErrSessionWriteGuarded
				if !errors.As(err, &guarded) {
					t.Fatalf("want active write guard, got %v", err)
				}
			case "tampered", "missing":
				if err == nil || !strings.HasPrefix(err.Error(), "Export verification failed;") {
					t.Fatalf("want verification failure, got %v", err)
				}
			case "rollback":
				if err == nil || !strings.Contains(err.Error(), "fixture refusal") {
					t.Fatalf("want failed transaction, got %v", err)
				}
			default:
				if err != nil || len(removed) > 0 {
					t.Fatalf("unexpected delete: %v %v", removed, err)
				}
			}
			var n int
			if err := db.SQL.QueryRow(`SELECT count(*) FROM sessions WHERE id IN ('owner','child','grandchild','fork','tip')`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			want := 5
			if tc.name == "success" {
				want = 2
			}
			if n != want {
				t.Errorf("%d rows left; want %d", n, want)
			}
		})
	}
}
