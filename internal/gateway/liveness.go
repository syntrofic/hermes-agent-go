package gateway

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"syscall"
)

const pidFileName = "gateway.pid"

// Snapshot is a local, file-backed view of whether a profile's gateway is
// running. P8b does not probe ports, dial HTTP, scan the process table for
// argv, talk to systemd/launchd, or unlink stale pid files.
type Snapshot struct {
	Running bool
	PIDs    []int
	Manager string
}

// ProbeHome reports liveness for one Hermes home from gateway.pid only.
// A live PID is accepted only when the process exists; this function never
// removes the pid file (official current-profile status may unlink a stale
// file — this port stays read-only).
func ProbeHome(hermesHome string) Snapshot {
	rec := readPIDRecord(pidPath(hermesHome))
	if rec == nil {
		return Snapshot{Manager: "manual process"}
	}
	pid, ok := rec["pid"]
	if !ok {
		return Snapshot{Manager: "manual process"}
	}
	n, err := asInt(pid)
	if err != nil || n <= 0 || !pidExists(n) || !ownerMatches(hermesHome, rec, n) {
		return Snapshot{Manager: "manual process"}
	}
	return Snapshot{Running: true, PIDs: []int{n}, Manager: "manual process"}
}

func pidPath(hermesHome string) string {
	return hermesHome + string(os.PathSeparator) + pidFileName
}

func readPIDRecord(path string) map[string]any {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	s := strings.TrimPrefix(strings.TrimSpace(string(raw)), "\ufeff")
	if s == "" {
		return nil
	}
	var payload any
	if err := json.Unmarshal([]byte(s), &payload); err != nil {
		n, convErr := strconv.Atoi(s)
		if convErr != nil {
			return nil
		}
		return map[string]any{"pid": n}
	}
	switch v := payload.(type) {
	case float64:
		return map[string]any{"pid": int(v)}
	case map[string]any:
		return v
	default:
		return nil
	}
}

func asInt(v any) (int, error) {
	switch t := v.(type) {
	case int:
		return t, nil
	case int64:
		return int(t), nil
	case float64:
		return int(t), nil
	case json.Number:
		n, err := t.Int64()
		return int(n), err
	case string:
		return strconv.Atoi(strings.TrimSpace(t))
	default:
		return 0, strconv.ErrSyntax
	}
}

func pidExists(pid int) bool {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	// Signal 0 does not deliver a signal; ESRCH means the pid is gone.
	err = proc.Signal(syscall.Signal(0))
	if err == nil {
		return true
	}
	if err == syscall.EPERM {
		// Process exists but we cannot signal it.
		return true
	}
	return false
}
