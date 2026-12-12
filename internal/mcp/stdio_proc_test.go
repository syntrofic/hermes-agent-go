package mcp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestConnectStdioCloseKillsChild checks Session.Close reaps the stdio child via
// proc.KillTree (process-group teardown), so the wrapper PID is gone after Close.
func TestConnectStdioCloseKillsChild(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "echo-fixture")
	build := exec.Command("go", "build", "-o", bin, "./testdata/echo_server")
	build.Dir = "."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fixture: %v\n%s", err, out)
	}
	pidFile := filepath.Join(dir, "pid")
	wrapper := filepath.Join(dir, "wrap.sh")
	body := "#!/usr/bin/env bash\necho $$ >\"" + pidFile + "\"\nexec \"" + bin + "\"\n"
	if err := os.WriteFile(wrapper, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sess, err := Connect(ctx, Server{Name: "echo", Command: wrapper}, os.Getenv)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		_ = sess.Close()
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		_ = sess.Close()
		t.Fatalf("bad pid %q", raw)
	}
	if err := sess.Close(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if err := syscall.Kill(pid, 0); err != nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("pid %d still alive after Close", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
