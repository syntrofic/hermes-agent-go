package tools

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func backgroundTestProc(t *testing.T, env Env, args map[string]any) string {
	t.Helper()
	args["background"] = true
	m := asMap(t, Terminal(args, env))
	sid, _ := m["session_id"].(string)
	if sid == "" || m["exit_code"] != float64(0) || m["pid"] == nil {
		t.Fatalf("spawn: %v", m)
	}
	t.Cleanup(func() { ProcessManage(map[string]any{"action": "kill", "session_id": sid}, env) })
	return sid
}

func manageTestProc(t *testing.T, env Env, id, action string, more ...map[string]any) map[string]any {
	t.Helper()
	args := map[string]any{"action": action, "session_id": id, "timeout": 5}
	for _, m := range more {
		for k, v := range m {
			args[k] = v
		}
	}
	return asMap(t, ProcessManage(args, env))
}

func TestTerminalPTYInteract(t *testing.T) {
	env := p5env(t)
	id := backgroundTestProc(t, env, map[string]any{"command": `test -t 0 && stty size && read -r line && printf 'got=%s\n' "$line"; if ! read -r next; then echo eof; fi`, "pty": true})
	deadline := time.Now().Add(10 * time.Second)
	for {
		m := manageTestProc(t, env, id, "poll")
		if out, _ := m["output_preview"].(string); strings.Contains(out, "30 120") {
			break
		}
		if m["status"] != "running" || time.Now().After(deadline) {
			t.Fatalf("PTY not ready: %v", m)
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, op := range []struct {
		action, data string
		count        int
	}{{"write", "ab", 2}, {"submit", "字", 2}} {
		m := manageTestProc(t, env, id, op.action, map[string]any{"data": op.data})
		if m["status"] != "ok" || m["bytes_written"] != float64(op.count) {
			t.Fatalf("%v: %v", op, m)
		}
	}
	if m := manageTestProc(t, env, id, "close"); m["message"] != "EOF sent" {
		t.Fatal(m)
	}
	m := manageTestProc(t, env, id, "wait")
	out, _ := m["output"].(string)
	if m["status"] != "exited" || m["exit_code"] != float64(0) || !strings.Contains(out, "got=ab字") || !strings.Contains(out, "30 120") || !strings.Contains(out, "eof") {
		t.Fatalf("%v", m)
	}
	if m := manageTestProc(t, env, id, "submit"); m["status"] != "already_exited" || m["error"] != "Process has already finished" {
		t.Fatal(m)
	}
}

func TestTerminalPTYQueriesAcrossReads(t *testing.T) {
	var q ptyQueries
	var out, replies []byte
	for _, s := range []string{"a\x1b[1", "8t\x1b[5n\x1b", "\x1b[?25$", "p\x1b[6n\x1b[31m", "b\x1b["} {
		o, r := q.process([]byte(s))
		out = append(out, o...)
		replies = append(replies, r...)
	}
	if string(out) != "a\x1b\x1b[31mb" || string(replies) != "\x1b[8;30;120t\x1b[0n\x1b[?25;0$y\x1b[1;1R" || string(q.pending) != "\x1b[" {
		t.Fatalf("output=%q replies=%q tail=%q", out, replies, q.pending)
	}
}

func TestProcessPipeStdinAndWait(t *testing.T) {
	t.Setenv("TERMINAL_TIMEOUT", "1")
	env := p5env(t)
	env.State = NewFiniteSessionState()
	id := backgroundTestProc(t, env, map[string]any{"command": "printf ready; sleep 30"})
	for _, action := range []string{"write", "submit", "close"} {
		m := manageTestProc(t, env, id, action)
		if m["status"] != "error" || !strings.Contains(m["error"].(string), "without stdin") {
			t.Fatal(m)
		}
	}
	if m := manageTestProc(t, env, id, "wait", map[string]any{"timeout": 0}); m["error"] != "timeout must be positive (got 0)" {
		t.Fatal(m)
	}
	m := manageTestProc(t, env, id, "wait")
	if m["status"] != "timeout" || m["process_running"] != true || !strings.Contains(m["timeout_note"].(string), "clamped") || m["error"] != nil {
		t.Fatal(m)
	}
	if m := manageTestProc(t, env, id, "kill"); m["status"] != "killed" || m["termination_source"] != "process.kill" {
		t.Fatal(m)
	}
	if m := manageTestProc(t, env, id, "kill"); m["status"] != "already_exited" || m["exit_code"] != float64(-15) {
		t.Fatal(m)
	}
}

func TestProcessLogsAndReceipts(t *testing.T) {
	env := p5env(t)
	env.TaskID = "test-receipt"
	id := backgroundTestProc(t, env, map[string]any{"command": `printf 'one\n\033[31mtwo\033[0m\n'; printf '三\n' >&2; (exit 4)`})
	if m := manageTestProc(t, env, id, "wait"); m["output"] != "one\ntwo\n三\n" || m["exit_code"] != float64(4) {
		t.Fatal(m)
	}
	file := filepath.Join(env.HermesHome, "logs", "process-results", id+".json")
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("receipt=%v err=%v", info, err)
	}
	env.State = NewSessionState()
	if m := manageTestProc(t, env, id[5:9], "poll"); m["output_preview"] != "one\ntwo\n三\n" || m["pid"] != nil || m["status"] != "exited" {
		t.Fatal(m)
	}
	for _, tc := range []struct {
		offset any
		want   string
	}{{nil, "two\n三"}, {0, "one\ntwo"}, {1, "two\n三"}, {20, ""}} {
		m := manageTestProc(t, env, id, "log", map[string]any{"offset": tc.offset, "limit": 2})
		if m["output"] != tc.want || m["total_lines"] != float64(3) {
			t.Fatalf("%+v: %+v", tc, m)
		}
	}
	env.TaskID = "different-conversation"
	if m := manageTestProc(t, env, id, "poll"); m["status"] != "not_found" {
		t.Fatal(m)
	}
	db, err := store.Open(store.DefaultPath(env.HermesHome))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.SQL.Exec(`INSERT INTO sessions (id,source,started_at,parent_session_id,end_reason,model_config) VALUES
		('test-receipt','cli',0,NULL,'compression','{}'),
		('continued','cli',1,'test-receipt',NULL,'{}'),
		('branch','cli',2,'test-receipt',NULL,'{"_branched_from":"test-receipt"}'),
		('child','cli',3,'test-receipt',NULL,'{"_delegate_from":"test-receipt"}'),
		('tool-child','tool',4,'test-receipt',NULL,'{}')`); err != nil {
		t.Fatal(err)
	}
	for owner, want := range map[string]string{"continued": "exited", "branch": "not_found", "child": "not_found", "tool-child": "not_found"} {
		env.TaskID = owner
		if m := manageTestProc(t, env, id, "poll"); m["status"] != want {
			t.Fatalf("%s got %v", owner, m)
		}
	}
}

func TestProcessOutputTailAndUTF8(t *testing.T) {
	p := &bgProc{}
	_, _ = p.Write([]byte(strings.Repeat("x", maxProcessChars+5) + "\xe5"))
	_, _ = p.Write([]byte("\xad\x97"))
	if len(p.output) != maxProcessChars || p.tail(2) != "x字" {
		t.Fatalf("tail=%q len=%d", p.tail(2), len(p.output))
	}
	if got := stripProcessANSI("a\x1b]2;test\x07\x1b[34mb\x1b[0m"); got != "ab" {
		t.Fatalf("%q", got)
	}
}

func TestProcessHandoffOwnership(t *testing.T) {
	parent := p5env(t)
	parent.TaskID = "test-parent"
	t.Cleanup(parent.State.ReleaseProcesses)
	child := parent.ChildProcessEnv()
	defer child.State.ReleaseProcesses()
	id := backgroundTestProc(t, child, map[string]any{"command": "read -r msg; echo done", "pty": true})
	if m := manageTestProc(t, parent, id, "poll"); m["status"] != "not_found" {
		t.Fatal(m)
	}
	if m := manageTestProc(t, child, id, "handoff"); !strings.Contains(m["error"].(string), "requires") {
		t.Fatal(m)
	}
	if m := manageTestProc(t, child, id, "handoff", map[string]any{"data": "check the build"}); m["status"] != "handed_off" {
		t.Fatal(m)
	}
	child.State.ReleaseProcesses()
	if m := manageTestProc(t, child, id, "poll"); m["status"] != "not_found" {
		t.Fatal(m)
	}
	if m := manageTestProc(t, parent, id, "submit"); m["status"] != "ok" {
		t.Fatal(m)
	}
	p := parent.State.findProc(parent, id)
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		t.Fatal("did not exit")
	}
	notices := parent.State.ProcessNotifications()
	if len(notices) != 1 || !strings.Contains(notices[0], "check the build") || !strings.Contains(notices[0], "done") {
		t.Fatal(notices)
	}
	if len(parent.State.ProcessNotifications()) != 0 {
		t.Fatal("duplicate completion")
	}
}

func TestProcessPrefixAndOwnership(t *testing.T) {
	env := p5env(t)
	env.TaskID = "owner"
	id := backgroundTestProc(t, env, map[string]any{"command": "sleep 30"})
	for _, prefix := range []string{id[5:8], id[6:], "proc_", id + "x"} {
		if m := manageTestProc(t, env, prefix, "poll"); m["status"] != "not_found" {
			t.Fatal(prefix, m)
		}
	}
	other := env
	other.TaskID = "not-owner"
	if m := manageTestProc(t, other, id, "kill"); m["status"] != "not_found" {
		t.Fatal(m)
	}
	if m := manageTestProc(t, env, id[5:9], "poll"); m["status"] != "running" {
		t.Fatal(m)
	}
	env.State.registerProc(&bgProc{ID: id[:9] + "ZZZZ", owner: env.TaskID})
	if m := manageTestProc(t, env, id[5:9], "poll"); m["status"] != "not_found" {
		t.Fatal(m)
	}
}

func TestProcessReleaseAndPersistent(t *testing.T) {
	env := p5env(t)
	one := backgroundTestProc(t, env, map[string]any{"command": "sleep 30"})
	two := backgroundTestProc(t, env, map[string]any{"command": "sleep 30", "persist_on_release": true})
	env.State.ReleaseProcesses()
	if m := manageTestProc(t, env, one, "poll"); m["status"] != "exited" {
		t.Fatal(m)
	}
	if m := manageTestProc(t, env, two, "poll"); m["status"] != "running" {
		t.Fatal(m)
	}
}

func TestProcessOutputConcurrentReads(t *testing.T) {
	env := p5env(t)
	id := backgroundTestProc(t, env, map[string]any{"command": `i=0; while [ "$i" -lt 300 ]; do printf 'o%d\n' "$i"; i=$((i+1)); done; echo done >&2`})
	var wg sync.WaitGroup
	for _, action := range []string{"list", "poll", "log", "wait"} {
		wg.Go(func() {
			for range 5 {
				ProcessManage(map[string]any{"action": action, "session_id": id, "timeout": 5}, env)
			}
		})
	}
	wg.Wait()
	if m := manageTestProc(t, env, id, "log"); m["total_lines"] != float64(301) || !strings.HasSuffix(m["output"].(string), "o299\ndone") {
		t.Fatal(m)
	}
}

func TestProcessNotificationRenderingAndRateLimit(t *testing.T) {
	var l processWatchLimiter
	p := &bgProc{ID: "proc_1"}
	now := time.Now()
	for i := 0; i < 20; i++ {
		if l.admit(now, p) != (i < 15) {
			t.Fatal(i)
		}
	}
	if !l.admit(now.Add(30*time.Second), p) || len(p.events) != 2 || p.events[1]["suppressed"] != 5 {
		t.Fatal(p.events)
	}
	if s := formatProcessNotification(p.events[0]); !strings.Contains(s, "Watch-pattern overflow") {
		t.Fatal(s)
	}
	for _, tc := range []struct {
		evt  map[string]any
		want string
	}{
		{map[string]any{"type": "heartbeat", "elapsed": 3690, "seq": 2, "interval": 60, "omitted": 10, "output": "ok"}, "[Background process proc_1 heartbeat #2 — still running after 1h1m (next in 60s when there is new output; you will also be told when it exits).\nCommand: echo\nOutput since last heartbeat:\n...(10 earlier characters omitted)\nok]"},
		{map[string]any{"exit_code": -15, "completion_reason": "killed", "termination_source": "process.kill"}, "[IMPORTANT: Background process proc_1 terminated by process.kill (exit code -15, SIGTERM).\nCommand: echo\nOutput:\n]"},
		{map[string]any{"type": "watch_match", "pattern": "OK", "output": "OK", "suppressed": 2}, "[IMPORTANT: Background process proc_1 matched watch pattern \"OK\".\nCommand: echo\nMatched output:\nOK\n(2 earlier matches were suppressed by rate limit)]"},
	} {
		tc.evt["session_id"] = "proc_1"
		tc.evt["command"] = "echo"
		if s := formatProcessNotification(tc.evt); s != tc.want {
			t.Errorf("got %s want %s", s, tc.want)
		}
	}
}
