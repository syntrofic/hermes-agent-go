package tools

import (
	"strings"
	"testing"
	"time"
)

func TestTerminalEnvPersist(t *testing.T) {
	env := p5env(t)
	got := Terminal(map[string]any{"command": "export P5C_SESSION_VAR=hello-persist"}, env)
	if asMap(t, got)["exit_code"] != float64(0) {
		t.Fatalf("export %s", got)
	}
	if strings.Contains(got, "hello-persist") {
		t.Fatalf("env dump leaked into output %s", got)
	}
	got = Terminal(map[string]any{"command": "printf '%s' \"$P5C_SESSION_VAR\""}, env)
	m := asMap(t, got)
	if m["exit_code"] != float64(0) || m["output"] != "hello-persist" {
		t.Fatalf("persist %s", got)
	}
}

func TestProcessManageBackgroundPollWaitKill(t *testing.T) {
	env := p5env(t)
	got := Terminal(map[string]any{"command": "sleep 30", "background": true}, env)
	m := asMap(t, got)
	sid, _ := m["session_id"].(string)
	if m["output"] != "Background process started" || !strings.HasPrefix(sid, "proc_") {
		t.Fatalf("start %s", got)
	}
	// prefix lookup
	listed := ProcessManage(map[string]any{"action": "list"}, env)
	if !strings.Contains(listed, sid) {
		t.Fatalf("list %s", listed)
	}
	// hardline still blocked in background
	blocked := Terminal(map[string]any{"command": "rm -rf /", "background": true}, env)
	if asMap(t, blocked)["status"] != "blocked" {
		t.Fatalf("bg hardline %s", blocked)
	}
	// PTYs require a tracked background process.
	pty := Terminal(map[string]any{"command": "echo x", "pty": true}, env)
	if !strings.Contains(asMap(t, pty)["error"].(string), "pty requires background=true") {
		t.Fatalf("pty %s", pty)
	}
	killed := ProcessManage(map[string]any{"action": "kill", "session_id": sid[5:9]}, env) // prefix
	km := asMap(t, killed)
	if err, _ := km["error"].(string); strings.Contains(err, "not found") {
		t.Fatalf("kill prefix %s", killed)
	}
	// wait a moment for reaping
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		poll := ProcessManage(map[string]any{"action": "poll", "session_id": sid}, env)
		st, _ := asMap(t, poll)["status"].(string)
		if st != "running" {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("process still running after kill")
}

func TestProcessManageUnknownAndMissing(t *testing.T) {
	env := p5env(t)
	got := ProcessManage(map[string]any{"action": "handoff", "session_id": "proc_nope"}, env)
	if !strings.Contains(asMap(t, got)["error"].(string), "handoff is only available to a running subagent") {
		t.Fatalf("handoff %s", got)
	}
	got = ProcessManage(map[string]any{"action": "poll"}, env)
	if !strings.Contains(asMap(t, got)["error"].(string), "session_id is required") {
		t.Fatalf("need sid %s", got)
	}
	got = ProcessManage(map[string]any{"action": "frob"}, env)
	if !strings.Contains(asMap(t, got)["error"].(string), "Unknown process action") {
		t.Fatalf("unknown %s", got)
	}
}

func TestDispatchRoutesProcessManage(t *testing.T) {
	env := p5env(t)
	got := Dispatch("process_manage", `{"action":"list"}`, env)
	if asMap(t, got)["processes"] == nil {
		t.Fatalf("dispatch %s", got)
	}
}
