package tuigateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/cron"
)

func TestCronManageProfile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HERMES_HOME", home)
	dir := filepath.Join(home, "profiles", "work")
	if e := os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	call := func(p ownerParams) ownerParams {
		t.Helper()
		p["profile"] = "work"
		r := ownerRPC(t, Conn{}, "cron.manage", p, "")
		if r["success"] != true {
			t.Fatalf("request %v got %v", p, r)
		}
		return r
	}
	added := call(ownerParams{"action": "add", "prompt": "local", "name": "first", "repeat": " 3 ", "schedule": "every 2h", "continuity": "on", "deliver": "local"})
	job, e := cron.NewStore(dir).Get(added["job_id"].(string))
	var refs []string
	if e != nil || job.Repeat.Times == nil || *job.Repeat.Times != 3 || json.Unmarshal(job.Extra["context_from"], &refs) != nil || len(refs) != 1 || refs[0] != "self" {
		t.Fatalf("job %+v %v", job, e)
	}
	list := func(include any, expected int) {
		t.Helper()
		r := call(ownerParams{"include_disabled": include})
		if r["scoped"] != "work" || r["count"] != float64(expected) {
			t.Fatalf("list %v", r)
		}
	}
	list(nil, 1)
	call(ownerParams{"action": "pause", "name": "first"})
	list("no", 0)
	list("true", 1)
	call(ownerParams{"action": "resume", "name": job.ID})
	list(false, 1)
	if r := ownerRPC(t, Conn{}, "cron.manage", ownerParams{}, ""); r["count"] != float64(0) || r["scoped"] != nil {
		t.Fatal(r)
	}
	ownerRPC(t, Conn{}, "cron.manage", ownerParams{"profile": "../work"}, "profile '../work' not found")
	ownerRPC(t, Conn{OwnerCapabilities: map[string]bool{"session:read": true}}, "cron.manage", ownerParams{"action": "remove", "name": "first"}, "permission_denied")
	call(ownerParams{"action": "remove", "name": "first"})
	list(true, 0)
	if os.Getenv("HERMES_HOME") != home {
		t.Fatal("profile escaped request")
	}
}
