package cron

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

// Cancellation is scoped to one execution. It never kills a process by PID
// (a single gateway can own many runs) or disables the job's schedule.
type Cancellation struct {
	ExecutionID string
	Status      string
	PID         int
}

func executionLive(pid int, started sql.NullInt64) bool {
	if !proc.PidExists(pid) || proc.IsZombie(pid) {
		return false
	}
	if !started.Valid {
		return pid == os.Getpid()
	}
	actual, err := proc.ProcessStartTime(pid)
	if err != nil {
		return true
	}
	// gateway.status.start_time_fingerprints_match allows two seconds of drift.
	delta := int64(actual) - started.Int64
	return delta >= -200 && delta <= 200
}

// liveExecution searches all in-flight rows: a refused run can create a newer
// failed row without changing the ownership of the run we need to stop.
func liveExecution(db *sql.DB, jobID string) (*Cancellation, error) {
	rows, err := db.Query("SELECT id,pid,process_started_at,status FROM executions WHERE job_id=? AND status IN ('claimed','running') ORDER BY julianday(claimed_at) DESC,claimed_at DESC,id DESC", jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var rec Cancellation
		var start sql.NullInt64
		if err := rows.Scan(&rec.ExecutionID, &rec.PID, &start, &rec.Status); err != nil {
			return nil, err
		}
		if executionLive(rec.PID, start) {
			return &rec, nil
		}
	}
	return nil, rows.Err()
}

func safeComponent(id string) bool {
	return strings.TrimSpace(id) != "" && id != "." && id != ".." && !strings.ContainsAny(id, "/\\\x00")
}

func (s *Store) cancelPath(id string) string { return filepath.Join(s.Dir(), "cancels", id+".cancel") }

func (s *Store) Inflight(jobID string) (*Cancellation, error) {
	db, err := s.openLedgerDB("executions.db", 30000, true, initExecutions)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return liveExecution(db, jobID)
}

func (s *Store) CancelRun(jobID, reason string) (*Cancellation, error) {
	live, err := s.Inflight(jobID)
	if err != nil || live == nil {
		return nil, err
	}
	if !safeComponent(live.ExecutionID) {
		return nil, fmt.Errorf("Not a usable execution id: %q", live.ExecutionID)
	}
	path := s.cancelPath(live.ExecutionID)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("invalid cron cancellation directory: %s", dir)
	}
	if reason == "" {
		reason = "cancelled on request (hermes cron cancel)"
	}
	if err := publishCancel(path, strings.TrimSpace(reason)); err != nil {
		return nil, err
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".cancel") || !entry.Type().IsRegular() {
			continue
		}
		if info, err := entry.Info(); err == nil && info.ModTime().Before(s.now().Add(-24*time.Hour)) {
			os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
	return live, nil
}

// Publish a complete marker atomically. First reason wins, even across
// concurrent CLI invocations. Fall back to O_EXCL on filesystems without links.
func publishCancel(path, reason string) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".request-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.WriteString(reason)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	if err := os.Link(f.Name(), path); err == nil || errors.Is(err, os.ErrExist) {
		return nil
	}
	f, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString(reason)
	return errors.Join(err, f.Close())
}
