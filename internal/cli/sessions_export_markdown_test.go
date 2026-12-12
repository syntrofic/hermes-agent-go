package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestSessionsExportMarkdownVerifiedDelete(t *testing.T) {
	dir := fixtureHome(t)
	db, err := store.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.SQL.Exec(`INSERT INTO sessions(id,source,started_at,parent_session_id,model_config)
		VALUES('worker','tool',123,'sess-alpha','{"_delegate_from":"sess-alpha"}');
		INSERT INTO messages(session_id,role,content,timestamp) VALUES('worker','user','delegate content',123);`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(dir, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"sess-alpha", "worker", "sess-beta"} {
		if err = os.WriteFile(filepath.Join(dir, "sessions", id+".jsonl"), []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(dir, "files")
	args := []string{"sessions", "export", target, "--format", "qmd", "--session-id", "sess-alp", "--delete-after-verified", "--yes", "--redact"}
	code, so, se := run(args...)
	want := "Exported 2 sessions (3 messages) to " + target + "\nDeleted exported session 'sess-alpha' and 1 delegate session.\n"
	if code != 0 || so != want || se != "" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, so, se)
	}
	for _, name := range []string{"manifest.jsonl", "sess-alpha-alpha-chat.qmd", "worker-session.qmd"} {
		if _, err := os.Stat(filepath.Join(target, name)); err != nil {
			t.Error(err)
		}
	}
	db, err = store.OpenReadOnly(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, id := range []string{"sess-alpha", "worker", "sess-beta"} {
		_, found, err := db.ResolveID(id)
		if err != nil || found != (id == "sess-beta") {
			t.Errorf("%s still found=%v: %v", id, found, err)
		}
		if _, err = os.Stat(filepath.Join(dir, "sessions", id+".jsonl")); os.IsNotExist(err) == found {
			t.Errorf("%s artifact inconsistent: %v", id, err)
		}
	}
}

func TestSessionsExportMarkdownBulkOverwrite(t *testing.T) {
	dir := fixtureHome(t)
	db, err := store.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.SQL.Exec(`UPDATE sessions SET ended_at=last_activity_at WHERE id='sess-alpha'`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "files")
	args := []string{"sessions", "export", target, "--format", "md", "--source", "cli"}
	if code, so, se := run(args...); code != 0 || se != "" || !strings.Contains(so, "Exported ") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, so, se)
	}
	if code, so, se := run(args...); code != 0 || se != "" || !strings.Contains(so, "Skipping existing export: ") || !strings.Contains(so, "Exported 0 session(s)") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, so, se)
	}
	if code, so, se := run(append(args, "--force")...); code != 0 || se != "" || strings.Contains(so, "Skipping") || strings.Contains(so, "Exported 0 session(s)") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, so, se)
	}
}
