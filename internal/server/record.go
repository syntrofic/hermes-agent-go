package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// RecordFileName is this port's file-local serve bind record (not a
// process-table scan, not the official spawn ledger).
const RecordFileName = "serve-backend.json"

// Record is the file-local bind of a loopback serve this port started.
type Record struct {
	PID  int    `json:"pid"`
	Host string `json:"host"`
	Port int    `json:"port"`
	Mode string `json:"mode"`
	Argv string `json:"argv,omitempty"`
}

func recordPath() string {
	return filepath.Join(home.Dir(), RecordFileName)
}

// WriteRecord stores a 0600 bind record under $HERMES_HOME. It does not
// store the session token.
func WriteRecord(rec Record) error {
	if rec.Mode == "" {
		rec.Mode = "serve"
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	path := recordPath()
	tmp := path + ".tmp"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ReadRecord returns the file-local record, or nil if missing/unreadable.
func ReadRecord() *Record {
	raw, err := os.ReadFile(recordPath())
	if err != nil {
		return nil
	}
	var rec Record
	if json.Unmarshal(raw, &rec) != nil || rec.PID <= 0 || rec.Port <= 0 {
		return nil
	}
	return &rec
}

// RemoveRecord deletes the file-local bind record.
func RemoveRecord() {
	_ = os.Remove(recordPath())
}

// LiveRecord returns the record only if its pid is still alive. It does not
// unlink a stale file (stop/status decide that).
func LiveRecord() *Record {
	rec := ReadRecord()
	if rec == nil || !pidExists(rec.PID) {
		return nil
	}
	return rec
}

func pidExists(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}

// SignalStop sends SIGTERM to rec.PID unless that pid is this process
// (tests start serve in-process; the caller then closes Interrupt).
func SignalStop(rec Record) error {
	if rec.PID == os.Getpid() {
		return nil
	}
	p, err := os.FindProcess(rec.PID)
	if err != nil {
		return err
	}
	return p.Signal(syscall.SIGTERM)
}

// WaitPIDGone waits until pid exits or the timeout elapses.
func WaitPIDGone(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !pidExists(pid) {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return !pidExists(pid)
}
