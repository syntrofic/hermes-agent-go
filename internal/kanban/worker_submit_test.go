package kanban

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKanbanWorkerClientScope(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("HERMES_KANBAN_HOME", dir)
	t.Setenv("HERMES_KANBAN_WORKSPACES_ROOT", "")
	t.Setenv("HERMES_KANBAN_BOARD", "default")
	t.Setenv("HERMES_TUI_GATEWAY_URL", "")
	t.Setenv("HERMES_SESSION_CHAT_ID", "not-for-worker")
	if _, e := CreateBoard("other", MetaPatch{}); e != nil {
		t.Fatal(e)
	}
	profile := "default"
	task := Task{ID: "t_123456", Assignee: &profile, WorkspaceKind: "scratch"}
	ws, _, e := ResolveWorkspaceWithBranch(task, "other")
	if e != nil || ws != filepath.Join(WorkspacesRoot("other"), task.ID) {
		t.Fatal(ws, e)
	}
	run := int64(9)
	lock := HostPrefix() + "fixture"
	cmd, e := receiptCommand(task, ws, "other", lock, &run)
	if e != nil {
		t.Fatal(e)
	}
	exe, _ := os.Executable()
	if cmd.Path != exe || cmd.Dir != ws || strings.Join(cmd.Args[1:], " ") != "kanban worker t_123456" {
		t.Fatal("wrong worker command")
	}
	env := map[string]string{}
	for _, entry := range cmd.Env {
		k, v, _ := strings.Cut(entry, "=")
		env[k] = v
	}
	if env["HERMES_KANBAN_RUN_ID"] != "9" || env["HERMES_KANBAN_CLAIM_LOCK"] != lock || env["HERMES_KANBAN_BOARD"] != "other" || env["HERMES_SESSION_CHAT_ID"] != "" || env["HERMES_KANBAN_TASK"] != task.ID {
		t.Fatal("invalid worker scope")
	}
	if !samePath(env["HERMES_KANBAN_DB"], DBPath("other")) {
		t.Fatal("incorrect board")
	}
	// Negative checks never send any signal, even to the current process.
	pid := sql.NullInt64{Int64: int64(os.Getpid()), Valid: true}
	if info := terminateReclaimedWorker(task.ID, pid, &lock, processFingerprint(os.Getpid())); info["termination_attempted"] != false {
		t.Fatal(info)
	}
	pid.Int64 = 1
	if info := terminateReclaimedWorker(task.ID, pid, &lock, UnverifiedWorkerFingerprint); info["termination_attempted"] != false {
		t.Fatal(info)
	}
}
