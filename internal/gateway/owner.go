package gateway

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/pyjsonfile"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func canonicalPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return abs
}

func ownerMatches(home string, rec map[string]any, pid int) bool {
	if path, ok := rec["hermes_home"].(string); ok && path != "" && canonicalPath(path) != canonicalPath(home) {
		return false
	}
	if kind, ok := rec["kind"].(string); ok && kind != "" && kind != "hermes-gateway" {
		return false
	}
	if value := rec["start_time"]; value != nil {
		expected, err := asInt(value)
		if err != nil || expected <= 0 {
			return false
		}
		actual, err := proc.ProcessStartTime(pid)
		if err != nil || uint64(expected) != actual {
			return false
		}
	}
	return !proc.IsZombie(pid)
}

// PublishOwner runs after the runtime has acquired gateway.lock. The caller
// must defer cleanup before releasing that lock. Never delete another owner's
// record, including a new file with an identical PID after PID reuse.
func PublishOwner(home string) (func(), error) {
	path := pidPath(home)
	pid := os.Getpid()
	start, err := proc.ProcessStartTime(pid)
	if err != nil {
		return nil, err
	}
	if ProbeHome(home).Running {
		return nil, errors.New("a gateway is already running for this profile")
	}
	item := pyval.NewMap()
	item.Set("kind", "hermes-gateway")
	item.Set("pid", int64(pid))
	item.Set("start_time", int64(start))
	item.Set("hermes_home", canonicalPath(home))
	// Only public command identity belongs here. CLI arguments can contain keys.
	item.Set("argv", []any{filepath.Base(os.Args[0]), "gateway", "run"})
	if err := pyjsonfile.SaveAtomic(path, item, 0600); err != nil {
		return nil, err
	}
	created, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	return func() {
		current, err := os.Lstat(path)
		if err != nil || !os.SameFile(created, current) {
			return
		}
		record := readPIDRecord(path)
		p, _ := asInt(record["pid"])
		t, _ := asInt(record["start_time"])
		if p == pid && uint64(t) == start && record["kind"] == "hermes-gateway" && record["hermes_home"] == canonicalPath(home) {
			_ = os.Remove(path)
		}
	}, nil
}

// A stale numeric PID file remains useful as a display hint. It is never
// sufficient authority to terminate a process. Require both a matching live
// fingerprint and an independently verified command and profile.
func canStopGateway(home string, pid int, rec map[string]any) bool {
	if pid <= 1 || pid == os.Getpid() || rec["kind"] != "hermes-gateway" || rec["start_time"] == nil || !ownerMatches(home, rec, pid) {
		return false
	}
	argv := proc.ProcessArgv(pid)
	if len(argv) < 3 {
		return false
	}
	exe := strings.ToLower(filepath.Base(argv[0]))
	self, _ := os.Executable()
	if exe != "hermes" && exe != "hermes-go" && exe != "hermes-agent-go" && canonicalPath(argv[0]) != canonicalPath(self) {
		return false
	}
	root := proc.ProcessEnv(pid, "HERMES_HOME")
	if root == "" {
		user := proc.ProcessEnv(pid, "HOME")
		if user == "" {
			return false
		}
		root = filepath.Join(user, ".hermes"+proc.ProcessEnv(pid, "HERMES_DATA_DIR_SUFFIX"))
	}
	for i := 1; i < len(argv); i++ {
		if argv[i] == "gateway" && i+1 < len(argv) && argv[i+1] == "run" {
			return canonicalPath(root) == canonicalPath(home)
		}
		if (argv[i] == "--profile" || argv[i] == "-p") && i+1 < len(argv) {
			i++
			if argv[i] != "default" {
				root = filepath.Join(root, "profiles", argv[i])
			}
		} else if name, ok := strings.CutPrefix(argv[i], "--profile="); ok {
			if name != "default" {
				root = filepath.Join(root, "profiles", name)
			}
		} else {
			return false
		}
	}
	return false
}

func StopManual(home string, timeout time.Duration) (bool, error) {
	record := readPIDRecord(pidPath(home))
	pid, err := asInt(record["pid"])
	if err != nil || pid <= 1 || !pidExists(pid) || !ownerMatches(home, record, pid) {
		return false, nil
	}
	if !canStopGateway(home, pid, record) {
		return false, fmt.Errorf("cannot verify gateway process %d for this profile", pid)
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return false, err
	}
	defer process.Release()
	if !ownerMatches(home, record, pid) {
		return false, nil
	}
	if err := process.Signal(syscall.SIGTERM); err != nil {
		if errors.Is(err, os.ErrProcessDone) {
			return false, nil
		}
		return false, err
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !pidExists(pid) || !ownerMatches(home, record, pid) {
			return true, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false, fmt.Errorf("gateway process %d did not stop within %s", pid, timeout)
}
