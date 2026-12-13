package computeruse

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

func TestSessionCloseStyleManagerReleaseStopsDriver(t *testing.T) {
	profile := t.TempDir()
	driver := buildMCPDriverFixture(t, profile)
	logPath := filepath.Join(profile, "session-close-events.jsonl")
	t.Setenv("HERMES_CUA_DRIVER_CMD", driver)
	t.Setenv("HERMES_TEST_CUA_DRIVER_LOG", logPath)
	manager := NewManager()
	manager.run = func(timeout time.Duration, path string, args ...string) (string, int) {
		if path == "/usr/bin/codesign" {
			if len(args) > 0 && args[0] == "--verify" {
				return "", 0
			}
			return "Identifier=com.trycua.driver\nTeamIdentifier=4YEC26S9KF\n", 0
		}
		return RunDriver(timeout, path, args...)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	backend, err := manager.Get(ctx, profile, "stored-session-key", false)
	if err != nil {
		t.Fatal(err)
	}
	events := readDriverEvents(t, logPath)
	if len(events) == 0 {
		t.Fatal("driver events missing")
	}
	pid := events[0].PID
	if !manager.Release(profile, "stored-session-key") {
		t.Fatal("release did not find the session backend")
	}
	if _, err := backend.CallTool(context.Background(), "scroll", nil); err == nil {
		t.Fatal("backend remained callable after release")
	}
	events = readDriverEvents(t, logPath)
	counts := map[string]int{}
	for _, event := range events {
		counts[event.Kind]++
	}
	if counts["start_session"] != 1 || counts["end_session"] != 1 {
		t.Fatalf("release lifecycle %#v", events)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && proc.PidExists(pid) {
		time.Sleep(20 * time.Millisecond)
	}
	if proc.PidExists(pid) {
		t.Fatalf("driver process %d survived release", pid)
	}
	if manager.Release(profile, "stored-session-key") {
		t.Fatal("release was not idempotent")
	}
}

func TestDriverStopReceivesUnrestrictedEnvironment(t *testing.T) {
	profile := t.TempDir()
	driver := filepath.Join(profile, "cua-driver")
	if runtime.GOOS == "windows" {
		driver += ".exe"
	}
	socket := filepath.Join(profile, "daemon.sock")
	backend := &Backend{profileHome: profile, mode: "unrestricted", driver: driver, settings: Settings{}}
	daemon := &embeddedDaemon{socket: socket}
	if err := os.WriteFile(socket, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	var gotPath string
	var gotArgs []string
	var gotEnv map[string]string
	run := func(timeout time.Duration, path string, args ...string) (string, int) {
		if len(args) != 3 || args[0] != "stop" || args[1] != "--socket" || args[2] != socket {
			t.Fatalf("stop args %v", args)
		}
		return "", 0
	}
	runEnv := func(timeout time.Duration, path string, env map[string]string, args ...string) (string, int) {
		gotPath = path
		gotArgs = append([]string(nil), args...)
		gotEnv = env
		return run(timeout, path, args...)
	}
	daemon.stop(backend, run, runEnv)
	daemon.stop(backend, run, runEnv)
	if gotPath != driver || len(gotArgs) != 3 || gotArgs[0] != "stop" || gotArgs[1] != "--socket" || gotArgs[2] != socket {
		t.Fatalf("stop path=%q args=%v", gotPath, gotArgs)
	}
	if gotEnv["CUA_DRIVER_PERMISSION_MODE"] != "unrestricted" || gotEnv["CUA_DRIVER_DANGEROUSLY_BYPASS_APPROVALS"] != "1" {
		t.Fatalf("stop env %#v", gotEnv)
	}
	if runtime.GOOS != "windows" {
		if _, err := os.Stat(socket); !os.IsNotExist(err) {
			t.Fatalf("socket was not removed: %v", err)
		}
	}
}
