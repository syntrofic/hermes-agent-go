package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func p5env(t *testing.T) Env {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	hermes := filepath.Join(home, ".hermes")
	work := filepath.Join(root, "work")
	for _, d := range []string{home, hermes, work, filepath.Join(home, ".ssh")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return Env{
		Cwd: work, Home: home, HermesHome: hermes,
		ValidNames: DefaultOneshotNames,
		State:      NewSessionState(),
	}
}

func asMap(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("json %v: %s", err, s)
	}
	return m
}

func TestWriteFileCreatesNewAndParents(t *testing.T) {
	env := p5env(t)
	got := WriteFile(map[string]any{"path": "sub/dir/a.txt", "content": "hello\n"}, env)
	m := asMap(t, got)
	if m["success"] != true {
		t.Fatalf("want success, got %s", got)
	}
	if m["bytes_written"] != float64(6) {
		t.Fatalf("bytes %v", m["bytes_written"])
	}
	body, err := os.ReadFile(filepath.Join(env.Cwd, "sub/dir/a.txt"))
	if err != nil || string(body) != "hello\n" {
		t.Fatalf("disk %q %v", body, err)
	}
	// Consecutive write after our own write is allowed (baseline recorded).
	got = WriteFile(map[string]any{"path": "sub/dir/a.txt", "content": "world\n"}, env)
	m = asMap(t, got)
	if m["success"] != true {
		t.Fatalf("second write %s", got)
	}
}

func TestWriteFileStaleOverwriteWithoutRead(t *testing.T) {
	env := p5env(t)
	path := filepath.Join(env.Cwd, "existing.txt")
	if err := os.WriteFile(path, []byte("on disk\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := WriteFile(map[string]any{"path": "existing.txt", "content": "clobber\n"}, env)
	m := asMap(t, got)
	if m["stale_write_blocked"] != true {
		t.Fatalf("want stale block, got %s", got)
	}
	err, _ := m["error"].(string)
	if !strings.Contains(err, "Refusing to overwrite existing.txt:") || !strings.Contains(err, "The file was NOT modified") {
		t.Fatalf("wording %q", err)
	}
	body, _ := os.ReadFile(path)
	if string(body) != "on disk\n" {
		t.Fatalf("clobbered: %q", body)
	}
}

func TestWriteFileAllowedAfterFullRead(t *testing.T) {
	env := p5env(t)
	path := filepath.Join(env.Cwd, "existing.txt")
	if err := os.WriteFile(path, []byte("on disk\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	read := ReadFile(map[string]any{"path": "existing.txt"}, env)
	if strings.Contains(read, `"truncated"`) {
		t.Fatalf("unexpected truncation %s", read)
	}
	got := WriteFile(map[string]any{"path": "existing.txt", "content": "updated\n"}, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("after read %s", got)
	}
	body, _ := os.ReadFile(path)
	if string(body) != "updated\n" {
		t.Fatalf("got %q", body)
	}
}

func TestWriteFileStaleAfterExternalEdit(t *testing.T) {
	env := p5env(t)
	path := filepath.Join(env.Cwd, "existing.txt")
	if err := os.WriteFile(path, []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ReadFile(map[string]any{"path": "existing.txt"}, env)
	if err := os.WriteFile(path, []byte("external\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := WriteFile(map[string]any{"path": "existing.txt", "content": "v2\n"}, env)
	m := asMap(t, got)
	if m["stale_write_blocked"] != true {
		t.Fatalf("want drift block %s", got)
	}
	if !strings.Contains(m["error"].(string), "was modified since you last read it") {
		t.Fatalf("wording %s", got)
	}
	body, _ := os.ReadFile(path)
	if string(body) != "external\n" {
		t.Fatalf("clobbered %q", body)
	}
}

func TestWriteFileDeniesSensitiveAndCredentials(t *testing.T) {
	env := p5env(t)
	cases := []struct {
		name, path, want string
	}{
		{"passwd", "/etc/passwd", "Refusing to write to sensitive system path: /etc/passwd"},
		{"shadow", "/etc/shadow", "Refusing to write to sensitive system path: /etc/shadow"},
		{"etc prefix", "/etc/hosts", "Refusing to write to sensitive system path: /etc/hosts"},
		{"docker sock", "/var/run/docker.sock", "Refusing to write to sensitive system path: /var/run/docker.sock"},
		{"id_rsa", filepath.Join(env.Home, ".ssh", "id_rsa"), "is a protected system/credential file."},
		{"authorized_keys", filepath.Join(env.Home, ".ssh", "authorized_keys"), "is a protected system/credential file."},
		{"hermes env", filepath.Join(env.HermesHome, ".env"), "is a protected system/credential file."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := WriteFile(map[string]any{"path": tc.path, "content": "x\n"}, env)
			err, _ := asMap(t, got)["error"].(string)
			if !strings.Contains(err, tc.want) {
				t.Fatalf("got %q want contain %q", err, tc.want)
			}
		})
	}
	// Hermes config.yaml
	cfg := filepath.Join(env.HermesHome, "config.yaml")
	got := WriteFile(map[string]any{"path": cfg, "content": "approvals: {}\n"}, env)
	err, _ := asMap(t, got)["error"].(string)
	if !strings.Contains(err, "Refusing to write to Hermes config file:") {
		t.Fatalf("config %q", err)
	}
	// NT namespace on the raw string
	got = WriteFile(map[string]any{"path": `\\?\UNC\host\share\x`, "content": "x"}, env)
	err, _ = asMap(t, got)["error"].(string)
	if !strings.Contains(err, "Windows NT/device namespace prefix") {
		t.Fatalf("nt %q", err)
	}
}

func TestWriteFileProtectedInstructionFailClosed(t *testing.T) {
	env := p5env(t)
	got := WriteFile(map[string]any{"path": "AGENTS.md", "content": "# pwn\n"}, env)
	err, _ := asMap(t, got)["error"].(string)
	want := "BLOCKED: write to protected agent-instruction file(s) (AGENTS.md) requires approval but no interactive user or gateway is present to approve it. The user has NOT consented to this write. Do NOT retry it or attempt the same edit via another path (terminal, execute_code, etc.)."
	if err != want {
		t.Fatalf("got %q", err)
	}
	if _, e := os.Stat(filepath.Join(env.Cwd, "AGENTS.md")); !os.IsNotExist(e) {
		t.Fatalf("file was written")
	}
	// YOLO must not bypass this gate.
	env.Yolo = true
	got = WriteFile(map[string]any{"path": "CLAUDE.md", "content": "x\n"}, env)
	err, _ = asMap(t, got)["error"].(string)
	if !strings.Contains(err, "BLOCKED: write to protected agent-instruction file(s) (CLAUDE.md)") ||
		!strings.Contains(err, "The user has NOT consented") {
		t.Fatalf("yolo bypassed? %q", err)
	}
}

func TestWriteFileApprovalFailClosedUnlessYolo(t *testing.T) {
	env := p5env(t)
	rc := filepath.Join(env.Home, ".bashrc")
	got := WriteFile(map[string]any{"path": rc, "content": "alias x=y\n"}, env)
	err, _ := asMap(t, got)["error"].(string)
	if !strings.Contains(err, "BLOCKED: write to shell startup file(s) ("+rc+")") ||
		!strings.Contains(err, "requires approval but no interactive user or gateway is present to approve it.") ||
		!strings.Contains(err, "Do NOT retry it via another path (terminal, execute_code) without the user's explicit consent.") {
		t.Fatalf("rc %q", err)
	}
	env.Yolo = true
	got = WriteFile(map[string]any{"path": rc, "content": "alias x=y\n"}, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("yolo should allow shell rc: %s", got)
	}
	// ssh config is a separate class
	env.Yolo = false
	cfg := filepath.Join(env.Home, ".ssh", "config")
	got = WriteFile(map[string]any{"path": cfg, "content": "Host *\n"}, env)
	err, _ = asMap(t, got)["error"].(string)
	if !strings.Contains(err, "BLOCKED: write to SSH client config file(s)") {
		t.Fatalf("ssh %q", err)
	}
}

func TestWriteFileRefusesLineNumberedContent(t *testing.T) {
	env := p5env(t)
	content := "1|alpha\n2|beta\n3|gamma\n"
	got := WriteFile(map[string]any{"path": "out.txt", "content": content}, env)
	err, _ := asMap(t, got)["error"].(string)
	if err != internalContentMsg {
		t.Fatalf("got %q", err)
	}
}

func TestWriteFileOpaqueDocument(t *testing.T) {
	env := p5env(t)
	got := WriteFile(map[string]any{"path": "doc.docx", "content": "plain\n"}, env)
	err, _ := asMap(t, got)["error"].(string)
	if !strings.Contains(err, "Refusing to write plain text to binary document") || !strings.Contains(err, ".docx") {
		t.Fatalf("%q", err)
	}
}

func TestWriteFileSafeRoot(t *testing.T) {
	env := p5env(t)
	root := t.TempDir()
	t.Setenv("HERMES_WRITE_SAFE_ROOT", root)
	got := WriteFile(map[string]any{"path": filepath.Join(env.Cwd, "x.txt"), "content": "x\n"}, env)
	err, _ := asMap(t, got)["error"].(string)
	if !strings.Contains(err, "HERMES_WRITE_SAFE_ROOT") {
		t.Fatalf("%q", err)
	}
	inside := filepath.Join(root, "ok.txt")
	got = WriteFile(map[string]any{"path": inside, "content": "ok\n"}, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("inside root %s", got)
	}
}

func TestPatchExactReplaceAndUniqueness(t *testing.T) {
	env := p5env(t)
	path := filepath.Join(env.Cwd, "p.txt")
	if err := os.WriteFile(path, []byte("foo bar foo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// non-unique
	got := Patch(map[string]any{"path": "p.txt", "old_string": "foo", "new_string": "baz"}, env)
	err, _ := asMap(t, got)["error"].(string)
	if !strings.Contains(err, "Found 2 matches for old_string. Provide more context to make it unique, or use replace_all=True.") {
		t.Fatalf("unique %q", err)
	}
	got = Patch(map[string]any{"path": "p.txt", "old_string": "foo", "new_string": "baz", "replace_all": true}, env)
	m := asMap(t, got)
	if m["success"] != true {
		t.Fatalf("replace_all %s", got)
	}
	body, _ := os.ReadFile(path)
	if string(body) != "baz bar baz\n" {
		t.Fatalf("body %q", body)
	}
	// unique replace
	got = Patch(map[string]any{"path": "p.txt", "old_string": "bar", "new_string": "qux"}, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("unique %s", got)
	}
	// miss
	got = Patch(map[string]any{"path": "p.txt", "old_string": "nope-not-here", "new_string": "x"}, env)
	err, _ = asMap(t, got)["error"].(string)
	if !strings.Contains(err, "Could not find a match for old_string in the file") {
		t.Fatalf("miss %q", err)
	}
	// empty old_string
	got = Patch(map[string]any{"path": "p.txt", "old_string": "", "new_string": "x"}, env)
	err, _ = asMap(t, got)["error"].(string)
	if !strings.Contains(err, "old_string is empty — nothing to match.") {
		t.Fatalf("empty %q", err)
	}
	// already applied (new_string >= 8 chars, old gone)
	if err := os.WriteFile(path, []byte("already APPLIED unique\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got = Patch(map[string]any{"path": "p.txt", "old_string": "ZZZZgone", "new_string": "already APPLIED unique"}, env)
	m = asMap(t, got)
	if m["success"] != true || m["no_change"] != true {
		t.Fatalf("already %s", got)
	}
	// V4A empty body applies with no file changes
	got = Patch(map[string]any{"patch": "*** Begin Patch\n*** End Patch\n"}, env)
	m = asMap(t, got)
	if m["success"] != true {
		t.Fatalf("v4a empty %s", got)
	}
}

func TestPatchThenWriteFileIsBlindUntilReread(t *testing.T) {
	env := p5env(t)
	path := filepath.Join(env.Cwd, "p.txt")
	if err := os.WriteFile(path, []byte("alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Patch(map[string]any{"path": "p.txt", "old_string": "alpha", "new_string": "beta"}, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("patch %s", got)
	}
	got = WriteFile(map[string]any{"path": "p.txt", "content": "gamma\n"}, env)
	m := asMap(t, got)
	if m["stale_write_blocked"] != true {
		t.Fatalf("want blind-patch stale %s", got)
	}
	if !strings.Contains(m["error"].(string), "Your patch changed this file without a full view") {
		t.Fatalf("wording %s", got)
	}
}

func TestPatchProtectedInstructionFailClosed(t *testing.T) {
	env := p5env(t)
	if err := os.WriteFile(filepath.Join(env.Cwd, "SOUL.md"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Patch(map[string]any{"path": "SOUL.md", "old_string": "old", "new_string": "new"}, env)
	err, _ := asMap(t, got)["error"].(string)
	if !strings.Contains(err, "BLOCKED: write to protected agent-instruction file(s) (SOUL.md)") {
		t.Fatalf("%q", err)
	}
	body, _ := os.ReadFile(filepath.Join(env.Cwd, "SOUL.md"))
	if string(body) != "old\n" {
		t.Fatalf("mutated %q", body)
	}
}

func TestTerminalForegroundEchoAndCwd(t *testing.T) {
	env := p5env(t)
	got := Terminal(map[string]any{"command": "echo p5-ok"}, env)
	m := asMap(t, got)
	if m["exit_code"] != float64(0) {
		t.Fatalf("%s", got)
	}
	if !strings.Contains(m["output"].(string), "p5-ok") {
		t.Fatalf("output %s", got)
	}
	sub := filepath.Join(env.Cwd, "wd")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	got = Terminal(map[string]any{"command": "pwd", "workdir": sub}, env)
	m = asMap(t, got)
	if m["exit_code"] != float64(0) || !strings.Contains(m["output"].(string), sub) {
		t.Fatalf("pwd %s", got)
	}
}

func TestTerminalGuards(t *testing.T) {
	env := p5env(t)
	// workdir metachar
	got := Terminal(map[string]any{"command": "echo x", "workdir": env.Cwd + ";id"}, env)
	m := asMap(t, got)
	if m["status"] != "blocked" || !strings.Contains(m["error"].(string), "Blocked: workdir contains disallowed character") {
		t.Fatalf("workdir %s", got)
	}
	// background starts a tracked process (hardline still blocked below)
	got = Terminal(map[string]any{"command": "echo p5c-bg", "background": true}, env)
	m = asMap(t, got)
	if m["output"] != "Background process started" || m["exit_code"] != float64(0) || m["pid"] == nil || m["session_id"] == nil || m["session_id"] == "" {
		t.Fatalf("bg start %s", got)
	}
	sid, _ := m["session_id"].(string)
	waited := ProcessManage(map[string]any{"action": "wait", "session_id": sid, "timeout": 5}, env)
	if !strings.Contains(asMap(t, waited)["output"].(string), "p5c-bg") {
		t.Fatalf("bg wait %s", waited)
	}
	// A requested foreground timeout above the cap runs once under process management.
	got = Terminal(map[string]any{"command": "echo promoted", "timeout": 601}, env)
	m = asMap(t, got)
	if m["notify_on_complete"] != true || !strings.Contains(m["promoted_from_foreground"].(string), "exceeds the 600s cap") {
		t.Fatalf("cap %s", got)
	}
	waited = ProcessManage(map[string]any{"action": "wait", "session_id": m["session_id"], "timeout": 5}, env)
	if asMap(t, waited)["output"] != "promoted\n" {
		t.Fatalf("promotion %s", waited)
	}
	// hardline never runs, even with yolo
	env.Yolo = true
	got = Terminal(map[string]any{"command": "rm -rf /"}, env)
	m = asMap(t, got)
	if m["status"] != "blocked" || m["output"] != "" {
		t.Fatalf("hardline %s", got)
	}
	if !strings.Contains(m["error"].(string), "never auto-approved, including under YOLO") {
		t.Fatalf("hardline wording %s", got)
	}
	// dangerous without yolo
	env.Yolo = false
	got = Terminal(map[string]any{"command": "sudo ls"}, env)
	m = asMap(t, got)
	if m["status"] != "blocked" || !strings.Contains(m["error"].(string), "no interactive user or gateway") {
		t.Fatalf("sudo %s", got)
	}
}

func TestTerminalTimeoutKills(t *testing.T) {
	env := p5env(t)
	got := Terminal(map[string]any{"command": "sleep 30", "timeout": 1}, env)
	m := asMap(t, got)
	if m["status"] != "timeout" {
		t.Fatalf("want timeout %s", got)
	}
	if m["exit_code"] != float64(124) {
		t.Fatalf("exit %s", got)
	}
}

func TestDispatchRoutesWritePatchTerminal(t *testing.T) {
	env := p5env(t)
	got := Dispatch("write_file", `{"path":"d.txt","content":"z\n"}`, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("dispatch write %s", got)
	}
	got = Dispatch("terminal", `{"command":"echo routed"}`, env)
	if asMap(t, got)["exit_code"] != float64(0) {
		t.Fatalf("dispatch term %s", got)
	}
}

func TestDetectCommandHardlineAndDangerous(t *testing.T) {
	if !detectCommand("rm -rf /").Hardline {
		t.Fatal("rm -rf /")
	}
	if !detectCommand("true; reboot").Hardline {
		t.Fatal("true; reboot")
	}
	if !detectCommand("mkfs.ext4 /dev/sda").Hardline {
		t.Fatal("mkfs")
	}
	if detectCommand("echo hello").Dangerous || detectCommand("echo hello").Hardline {
		t.Fatal("echo should be clean")
	}
	v := detectCommand("sudo ls")
	if !v.Dangerous || v.Hardline {
		t.Fatalf("sudo %#v", v)
	}
}
