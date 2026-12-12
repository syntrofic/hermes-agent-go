package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
	"github.com/syntrofic/hermes-agent-go/internal/store"
	"github.com/syntrofic/hermes-agent-go/internal/tuigateway"
)

// The child owns a disposable profile. Leave a started admission in the
// database on process exit so startup recovery observes a provably dead PID.
func TestSessionsOwnerCrashChild(t *testing.T) {
	root := os.Getenv("HERMES_TEST_ISOLATED_SESSION_OWNER")
	if root == "" {
		t.Skip("child only")
	}
	if root != os.Getenv("HERMES_HOME") || root != os.Getenv("HOME") || filepath.Base(root) != "isolated-owner" {
		t.Fatal("unsafe child profile")
	}
	a, err := tuigateway.NewAuthority(context.Background(), root, "exited-owner")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	db, err := store.Open(store.DefaultPath(root))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	owner := store.GatewayOwner{Profile: root, Principal: fmt.Sprintf("uid:%d", os.Getuid()), Instance: a.Instance, Epoch: a.Epoch}
	for i, id := range []string{"lost", "held", "unrelated"} {
		if _, err = db.ReserveGatewaySession(owner, store.Session{ID: id, Source: "cli", CreatedSource: "cli", StartedAt: 1710000000}, "create-"+id, "digest", nil, false); err != nil {
			t.Fatal(err)
		}
		lease, err := db.BeginResumeTurn(id)
		if err != nil {
			t.Fatal(err)
		}
		principal := owner.Principal
		if i == 2 {
			principal = "uid:different-user"
		}
		if _, err = lease.Admit(principal, "request-"+id, "digest", "test", a.Epoch); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			if _, err = db.SQL.Exec("UPDATE session_turn_leases SET holder='external',expires_at=unixepoch()+500 WHERE conversation_id=?", id); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestSessionsLiveOwner(t *testing.T) {
	root := filepath.Join(t.TempDir(), "isolated-owner")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", root)
	t.Setenv("HERMES_TUI_GATEWAY_URL", "")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(exe, "-test.run=^TestSessionsOwnerCrashChild$")
	child.Env = append(os.Environ(), "HERMES_TEST_ISOLATED_SESSION_OWNER="+root)
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("child %v %s", err, out)
	}
	runtime, err := gatewayattach.StartRuntime(root)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Stop()
	db, err := store.Open(store.DefaultPath(root))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var admission string
	for id, want := range map[string]string{"lost": "unknown", "held": "started", "unrelated": "started"} {
		var got, aid string
		if err := db.SQL.QueryRow("SELECT admission_id,status FROM session_admissions WHERE target_session_id=?", id).Scan(&aid, &got); err != nil || got != want {
			t.Fatalf("%s got %q want %q %v", id, got, want, err)
		}
		if id == "lost" {
			admission = aid
		}
	}
	if code, out, stderr := run("sessions", "discard", "lost", "--yes"); code != 0 || stderr != "" || out != "Discarded "+admission+"\n" {
		t.Fatalf("discard %d %q %q", code, out, stderr)
	}
	path := filepath.Join(root, "claude.jsonl")
	if err = os.WriteFile(path, []byte(claudeTranscript), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, stderr := run("sessions", "import", path)
	id := regexp.MustCompile(`\d{8}_\d{6}_[0-9a-f]{6}`).FindString(out)
	if code != 0 || stderr != "" || id == "" {
		t.Fatalf("import %d %q %q", code, out, stderr)
	}
	var title string
	var revision, count int
	if err = db.SQL.QueryRow("SELECT title,runtime_revision,message_count FROM sessions WHERE id=?", id).Scan(&title, &revision, &count); err != nil || !strings.HasPrefix(title, "Imported from ") || revision != 2 || count != 2 {
		t.Fatalf("owner import %q %d %d %v", title, revision, count, err)
	}
	if code, out, stderr := run("sessions", "adopt"); code != 0 || stderr != "" || !strings.Contains(out, "Adopted 1 chat(s).") {
		t.Fatalf("adopt %d %q %q", code, out, stderr)
	}
	if code, out, stderr := run("sessions", "adopt"); code != 0 || stderr != "" || !strings.Contains(out, "Nothing to adopt") {
		t.Fatalf("re-adopt %d %q %q", code, out, stderr)
	}
	if err = db.SQL.QueryRow("SELECT count(*) FROM state_meta WHERE key IN (?,?)", "gateway.local_policy.v1:"+id, "gateway.local_legacy.v1:"+id).Scan(&count); err != nil || count != 2 {
		t.Fatalf("missing adoption receipts %d %v", count, err)
	}
}
