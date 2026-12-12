package server

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/console"
)

func TestConsoleWebSocket(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HERMES_HOME", root)
	other := filepath.Join(root, "profiles", "work")
	if err := os.MkdirAll(other, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "config.yaml"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	finished := make(chan struct{})
	var count atomic.Int32
	run := func(ctx context.Context, dir string, req console.Request) (string, error) {
		if dir != other {
			t.Errorf("profile: %q", dir)
		}
		count.Add(1)
		if req.Path == "status" {
			close(started)
			<-ctx.Done()
			close(finished)
			return "", ctx.Err()
		}
		return req.Path, nil
	}
	s, err := Listen(Options{Host: "127.0.0.1", Port: 0, Token: p10eToken, Role: "serve", RunConsole: run})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	base := "ws://" + s.Addr() + "/api/console"
	if code := closeCode(readClose(t, base, "")); code != WSCloseUnauthorized {
		t.Fatal(code)
	}
	addr := base + "?token=" + p10eToken + "&profile=work"
	if code := closeCode(readClose(t, addr, "https://foreign.invalid")); code != WSCloseForbidden {
		t.Fatal(code)
	}
	conn, err := dialWS(t, addr, "")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	push := func(kind, cmd string) { writeJSONLine(t, conn, map[string]any{"type": kind, "command": cmd}) }
	want := func(kind string) map[string]any {
		t.Helper()
		v := readJSON(t, conn)
		if v["type"] != kind {
			t.Fatalf("expected %s, got %v", kind, v)
		}
		return v
	}
	if ready := want("ready"); ready["profile"] != "work" {
		t.Fatal(ready)
	}
	push("confirm", "")
	want("error")
	push("command", "config set key example")
	want("confirm_required")
	want("complete")
	push("input", "status")
	want("error")
	push("confirm", "config set key different")
	want("error")
	if count.Load() != 0 {
		t.Fatal("executed before confirmation")
	}
	push("confirm", "")
	if v := want("output"); v["data"] != "config set" {
		t.Fatal(v)
	}
	want("complete")
	push("confirm", "")
	want("error")
	push("command", "status")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not start")
	}
	push("ping", "")
	want("pong")
	push("command", "version")
	want("error")
	push("cancel", "")
	if got := want("complete"); got["status"] != "cancelled" {
		t.Fatal(got)
	}
	select {
	case <-finished:
	default:
		t.Fatal("prompt returned before command stopped")
	}
	push("command", "history")
	if got := want("output"); got["data"] != "1: config set key example" {
		t.Fatal(got)
	}
	want("complete")
	push("command", "clear")
	want("clear")
	want("complete")
	push("command", "exit")
	if got := want("complete"); got["status"] != "exit" || got["prompt"] != "" {
		t.Fatal(got)
	}
	if count.Load() != 2 {
		t.Fatal(count.Load())
	}
}
