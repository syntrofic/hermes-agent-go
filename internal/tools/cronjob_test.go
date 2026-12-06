package tools

import (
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
