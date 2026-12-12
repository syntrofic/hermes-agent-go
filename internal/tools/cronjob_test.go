package tools

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCronjobManageCreateListRemove(t *testing.T) {
	home := t.TempDir()
	env := Env{HermesHome: home}
	got := CronjobManage(map[string]any{
		"action": "create", "prompt": "TESTONLY check status", "schedule": "0 9 * * *", "name": "morning",
	}, env)
	m := asMap(t, got)
	if m["success"] != true {
		t.Fatalf("create: %s", got)
	}
	id, _ := m["job_id"].(string)
	if id == "" {
		t.Fatalf("no id: %s", got)
	}
	got = CronjobManage(map[string]any{"action": "list"}, env)
	m = asMap(t, got)
	if m["count"] != float64(1) {
		t.Fatalf("list: %s", got)
	}
	got = CronjobManage(map[string]any{"action": "pause", "job_id": id}, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("pause: %s", got)
	}
	got = CronjobManage(map[string]any{"action": "resume", "job_id": id}, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("resume: %s", got)
	}
	got = CronjobManage(map[string]any{"action": "remove", "job_id": id}, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("remove: %s", got)
	}
	got = CronjobManage(map[string]any{"action": "list"}, env)
	if asMap(t, got)["count"] != float64(0) {
		t.Fatalf("after remove: %s", got)
	}
	_ = filepath.Join(home, "cron")
}

func TestCronjobManageValidation(t *testing.T) {
	env := Env{HermesHome: t.TempDir()}
	got := CronjobManage(map[string]any{"action": "create", "prompt": "x"}, env)
	if asMap(t, got)["error"] != "schedule is required for create" {
		t.Fatalf("%s", got)
	}
	got = CronjobManage(map[string]any{"action": "run", "job_id": "x"}, env)
	if asMap(t, got)["success"] != false {
		t.Fatalf("%s", got)
	}
}

func TestCronjobManageEditRunAndCancel(t *testing.T) {
	h := t.TempDir()
	env := Env{HermesHome: h}
	if err := os.MkdirAll(filepath.Join(h, "scripts"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h, "scripts", "mock.sh"), []byte("echo ok"), 0600); err != nil {
		t.Fatal(err)
	}
	call := func(args map[string]any) map[string]any {
		t.Helper()
		res := asMap(t, CronjobManage(args, env))
		if res["success"] != true {
			t.Fatalf("%v -> %v", args, res)
		}
		return res
	}
	j := call(map[string]any{"action": "create", "schedule": "in 1h", "name": "test", "script": "mock.sh", "no_agent": true})
	id := j["job_id"]
	edited := call(map[string]any{"action": "update", "job_id": "test", "name": "new", "skills": []any{"one", "two"}})
	if edited["job"].(map[string]any)["name"] != "new" {
		t.Fatalf("%v", edited)
	}
	run := call(map[string]any{"action": "run", "job_id": id})
	got := run["job"].(map[string]any)
	if got["executed"] != true || got["execution_success"] != true || got["next_run_at"] != j["next_run_at"] || got["last_status"] != "ok" {
		t.Fatalf("%v", run)
	}
	if got := call(map[string]any{"action": "cancel", "job_id": "new"}); got["cancelled"] != false {
		t.Fatalf("%v", got)
	}
}

func TestCronjobManageToolsetOverrides(t *testing.T) {
	env := Env{HermesHome: t.TempDir()}
	manage := func(args map[string]any) map[string]any {
		t.Helper()
		r := asMap(t, CronjobManage(args, env))
		if r["success"] != true {
			t.Fatalf("args=%v result=%v", args, r)
		}
		return r
	}
	j := manage(map[string]any{"action": "create", "schedule": "in 1h", "prompt": "test only", "name": "restricted", "enabled_toolsets": []any{"file"}})
	ref := j["job_id"].(string)
	updated := manage(map[string]any{"action": "update", "job_id": ref, "enabled_toolsets": []any{}, "continuity": true, "name": "restricted2"})
	job := updated["job"].(map[string]any)
	if v, ok := job["enabled_toolsets"].([]any); !ok || len(v) != 0 {
		t.Fatalf("zero allowlist lost: %v", job)
	}
	if refs, ok := job["context_from"].([]any); !ok || len(refs) != 1 || refs[0] != "self" {
		t.Fatalf("self context lost: %v", job)
	}
}
