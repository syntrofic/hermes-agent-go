package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProcessCheckpointRecovery(t *testing.T) {
	env := p5env(t)
	env.TaskID = "test-owner"
	t.Setenv("HOME", env.Home)
	t.Setenv("HERMES_HOME", env.HermesHome)
	path := filepath.Join(env.HermesHome, processCheckpointName)
	// Preserve an unrelated worker's pending handoff verbatim.
	if err := os.WriteFile(path, []byte(`[{"session_id":"proc_foreign","output_log":"not-read","opaque":true}]`), 0600); err != nil {
		t.Fatal(err)
	}
	id := backgroundTestProc(t, env, map[string]any{"command": "sleep 60", "persist_on_release": true})
	env.State.ReleaseProcesses()
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	read := func() []json.RawMessage {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var rows []json.RawMessage
		if err := json.Unmarshal(b, &rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	rows := read()
	if len(rows) != 2 {
		t.Fatalf("%s", rows)
	}
	var record processCheckpoint
	if err := json.Unmarshal(rows[1], &record); err != nil || record.ID != id || record.Birth == 0 || record.Owner != env.TaskID || record.OwnerPID != os.Getpid() {
		t.Fatal(record, err)
	}
	fresh := env
	fresh.State = NewSessionState()
	if got := manageTestProc(t, fresh, id[5:], "poll"); got["detached"] != true || got["status"] != "running" || got["note"] != "Process recovered after restart -- output history unavailable" {
		t.Fatal(got)
	}
	if got := manageTestProc(t, fresh, id, "submit"); got["status"] != "error" || !strings.Contains(got["error"].(string), "recovered after a restart") {
		t.Fatal(got)
	}
	if got := manageTestProc(t, fresh, id, "list"); len(got["processes"].([]any)) != 1 {
		t.Fatal(got)
	}
	other := fresh
	other.TaskID = "somebody-else"
	if got := manageTestProc(t, other, id, "kill"); got["status"] != "not_found" {
		t.Fatal(got)
	}
	// A start-time mismatch must neither adopt nor signal the live job.
	fake := record
	fake.Birth++
	rows[1], _ = json.Marshal(fake)
	data, _ := json.Marshal(rows)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if got := manageTestProc(t, fresh, id, "kill"); got["status"] != "not_found" {
		t.Fatal(got)
	}
	// Replacing the ID on a live, non-recycled PID still cannot grant signal rights.
	fake = record
	fake.ID = newProcID()
	rows[1], _ = json.Marshal(fake)
	data, _ = json.Marshal(rows)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if got := manageTestProc(t, fresh, fake.ID, "kill"); got["status"] != "error" {
		t.Fatal(got)
	}
	if got := manageTestProc(t, env, id, "poll"); got["status"] != "running" {
		t.Fatal(got)
	}
	rows[1], _ = json.Marshal(record)
	data, _ = json.Marshal(rows)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if got := manageTestProc(t, fresh, id, "kill"); got["status"] != "killed" {
		t.Fatal(got)
	}
	if got := manageTestProc(t, env, id, "wait"); got["status"] != "exited" {
		t.Fatal(got)
	}
	if remaining := read(); len(remaining) != 1 || !strings.Contains(string(remaining[0]), `"opaque":true`) {
		t.Fatalf("remaining %s", remaining)
	}
}

func TestProcessCheckpointIsolationAndCleanup(t *testing.T) {
	env := p5env(t)
	env.TaskID = "test-isolation"
	outside := filepath.Join(t.TempDir(), "original")
	if err := os.WriteFile(outside, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(env.HermesHome, processCheckpointName)
	if err := os.Symlink(outside, alias); err != nil {
		t.Fatal(err)
	}
	id := backgroundTestProc(t, env, map[string]any{"command": "sleep 10"})
	fresh := env
	fresh.State = NewSessionState()
	if got := manageTestProc(t, fresh, id, "poll"); got["status"] != "not_found" {
		t.Fatal(got)
	}
	if s, err := os.Readlink(alias); err != nil || s != outside {
		t.Fatal(s, err)
	}
	if b, err := os.ReadFile(outside); err != nil || string(b) != "[]" {
		t.Fatal(string(b), err)
	}
	p := env.State.findProc(env, id)
	env.State.ReleaseProcesses()
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
		t.Fatal("process still running")
	}
}
