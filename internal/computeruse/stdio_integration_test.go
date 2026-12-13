package computeruse

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

type driverTestEvent struct {
	Kind string `json:"kind"`
	PID  int    `json:"pid"`
}

func buildMCPDriverFixture(t *testing.T, profile string) string {
	t.Helper()
	path := filepath.Join(profile, "cua-driver")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	if runtime.GOOS == "darwin" {
		path = filepath.Join(profile, "CuaDriver.app", "Contents", "MacOS", "cua-driver")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleExecutable</key><string>cua-driver</string>
<key>CFBundleIdentifier</key><string>com.trycua.driver.fixture</string>
<key>CFBundleName</key><string>CuaDriver</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleVersion</key><string>1</string>
</dict></plist>`
		if err := os.WriteFile(filepath.Join(filepath.Dir(filepath.Dir(path)), "Info.plist"), []byte(plist), 0600); err != nil {
			t.Fatal(err)
		}
	}
	build := exec.Command("go", "build", "-o", path, "./testdata/mcpdriver")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build cua-driver fixture: %v\n%s", err, output)
	}
	return path
}

func driverEnvForTest(backend *Backend) map[string]string {
	env := DriverChildEnv(backend.profileHome, backend.settings)
	env["CUA_DRIVER_PERMISSION_MODE"] = backend.mode
	if backend.mode == "unrestricted" {
		env["CUA_DRIVER_DANGEROUSLY_BYPASS_APPROVALS"] = "1"
	}
	env["HERMES_TEST_CUA_DRIVER_LOG"] = os.Getenv("HERMES_TEST_CUA_DRIVER_LOG")
	env["HERMES_TEST_CUA_DAEMON_HOLD"] = os.Getenv("HERMES_TEST_CUA_DAEMON_HOLD")
	return env
}

func readDriverEvents(t *testing.T, path string) []driverTestEvent {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	events := make([]driverTestEvent, 0, len(lines))
	for _, line := range lines {
		var event driverTestEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("driver event %q: %v", line, err)
		}
		events = append(events, event)
	}
	return events
}

func TestRealStdioDriverLifecycleAndMutationDoesNotReplay(t *testing.T) {
	profile := t.TempDir()
	driver := buildMCPDriverFixture(t, profile)
	logPath := filepath.Join(profile, "driver-events.jsonl")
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
	t.Cleanup(manager.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	backend, err := manager.Get(ctx, profile, "stdio-session", false)
	if err != nil {
		t.Fatal(err)
	}
	if !backend.supportsCapability("scroll", "input.scroll.coordinates") || !backend.supportsCapability("click", "accessibility.element_tokens") {
		t.Fatalf("live capabilities %#v", backend.capabilities)
	}
	if backend.supportsProperty("scroll", "x") != true || backend.supportsProperty("scroll", "y") != true {
		t.Fatalf("live scroll schema %#v", backend.schemas["scroll"])
	}
	backend.activePID, backend.activeWindowID = 11, 22
	result := backend.Scroll(nil, nil, intPointer(100), "down", 3, nil, "", false)
	if !result.OK {
		t.Fatalf("scroll %+v", result)
	}

	var stops sync.WaitGroup
	for range 8 {
		stops.Add(1)
		go func() {
			defer stops.Done()
			backend.Stop()
		}()
	}
	stops.Wait()
	if _, err := backend.CallTool(context.Background(), "scroll", nil); err == nil {
		t.Fatal("tool call succeeded after stop")
	}

	var events []driverTestEvent
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		events = readDriverEvents(t, logPath)
		if len(events) > 0 && events[len(events)-1].Kind == "exit" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(events) == 0 || events[len(events)-1].Kind != "exit" {
		t.Fatalf("driver did not exit: %#v", events)
	}
	counts := map[string]int{}
	positions := map[string]int{}
	pid := events[0].PID
	for i, event := range events {
		counts[event.Kind]++
		positions[event.Kind] = i
		if event.PID != pid {
			t.Fatalf("unexpected driver process %d, want %d", event.PID, pid)
		}
	}
	for _, kind := range []string{"initialize", "initialized", "tools/list", "start_session", "scroll", "end_session", "exit"} {
		if counts[kind] != 1 {
			t.Fatalf("%s count %d, events %#v", kind, counts[kind], events)
		}
	}
	ordered := []string{"initialize", "initialized", "tools/list", "start_session", "scroll", "end_session", "exit"}
	for i := 1; i < len(ordered); i++ {
		if positions[ordered[i-1]] >= positions[ordered[i]] {
			t.Fatalf("lifecycle order %#v", events)
		}
	}
	if proc.PidExists(pid) {
		t.Fatalf("driver process %d still exists", pid)
	}
}

func intPointer(value int) *int { return &value }

func TestEmbeddedDaemonStartupCancellationReapsChild(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("the fixture app daemon is owned by LaunchServices after open exits")
	}
	profile := t.TempDir()
	driver := buildMCPDriverFixture(t, profile)
	logPath := filepath.Join(profile, "daemon-events.jsonl")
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
	manager.runEnv = func(timeout time.Duration, path string, env map[string]string, args ...string) (string, int) {
		return RunDriverWithEnv(timeout, path, env, args...)
	}
	backend := &Backend{
		manager: manager, profileHome: profile, mode: "unrestricted", id: "cancel-session", driver: driver,
		settings: Settings{NoOverlay: true},
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	result := make(chan error, 1)
	go func() {
		_, err := startEmbeddedDaemon(ctx, backend, manager.run, manager.runEnv, driverEnvForTest(backend))
		result <- err
	}()
	var events []driverTestEvent
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(logPath); err == nil {
			events = readDriverEvents(t, logPath)
			if len(events) > 0 {
				break
			}
		} else {
			select {
			case err := <-result:
				t.Fatalf("startup returned before daemon: %v", err)
			default:
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(events) == 0 {
		t.Fatal("daemon did not start")
	}
	pid := events[0].PID
	cancel()
	select {
	case err := <-result:
		if err == nil || !strings.Contains(err.Error(), "context canceled") {
			t.Fatalf("startup result %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("startup did not observe cancellation")
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && proc.PidExists(pid) {
		time.Sleep(20 * time.Millisecond)
	}
	if proc.PidExists(pid) {
		t.Fatalf("daemon process %d survived cancellation", pid)
	}
}

func TestEmbeddedDaemonStartupFailureReapsChild(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("the fixture app daemon is owned by LaunchServices after open exits")
	}
	profile := t.TempDir()
	driver := buildMCPDriverFixture(t, profile)
	logPath := filepath.Join(profile, "daemon-events.jsonl")
	t.Setenv("HERMES_TEST_CUA_DRIVER_LOG", logPath)
	manager := NewManager()
	manifestPath := filepath.Join(profile, "capabilities.yaml")
	if err := os.WriteFile(manifestPath, []byte("version: 3\n"), 0600); err != nil {
		t.Fatal(err)
	}
	manager.run = RunDriver
	manager.runEnv = RunDriverWithEnv
	backend := &Backend{
		manager: manager, profileHome: profile, mode: "bounded", id: "failed-session", driver: driver,
		settings: Settings{NoOverlay: true, CapabilityManifest: manifestPath},
	}
	daemon, err := startEmbeddedDaemon(context.Background(), backend, manager.run, manager.runEnv, driverEnvForTest(backend))
	if err == nil || !strings.Contains(err.Error(), "startup timed out") {
		if daemon != nil {
			daemon.stop(backend, manager.run, manager.runEnv)
		}
		t.Fatalf("daemon %v, error %v", daemon, err)
	}
	events := readDriverEvents(t, logPath)
	if len(events) != 1 || events[0].Kind != "serve" || events[0].PID <= 0 {
		t.Fatalf("daemon events %#v", events)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && proc.PidExists(events[0].PID) {
		time.Sleep(20 * time.Millisecond)
	}
	if proc.PidExists(events[0].PID) {
		t.Fatalf("daemon process %d survived startup timeout", events[0].PID)
	}
}
