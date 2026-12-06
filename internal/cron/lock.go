package cron

import (
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// JobsLockTimeout is official _JOBS_LOCK_TIMEOUT_SECONDS (bounded flock wait).
const JobsLockTimeout = 15 * time.Second

var jobsFileMu sync.Mutex

// WithJobsLock serializes a load→modify→save critical section the way official
// `_jobs_lock` does: an in-process mutex plus a cross-process flock on
// `<cron dir>/.jobs.lock`. On flock timeout or unavailable flock, it degrades
// to in-process-only locking so the scheduler stays alive (#60703).
//
// TickExec and every mutating helper that must compose with lane 02's raw
// jobs.json API MUST go through this lock — do not invent a second lock scheme.
// Nested WithJobsLock deadlocks; keep critical sections flat (official nests via
// thread-local depth — lane 02 may widen this if raw helpers need nesting).
func (s *Store) WithJobsLock(fn func() error) error {
	jobsFileMu.Lock()
	defer jobsFileMu.Unlock()

	if err := s.EnsureDirs(); err != nil {
		return err
	}
	lockPath := filepath.Join(s.Dir(), ".jobs.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fn()
	}
	defer f.Close()

	deadline := time.Now().Add(JobsLockTimeout)
	acquired := false
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			acquired = true
			break
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if acquired {
		defer func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }()
	}
	return fn()
}

// JobsLockPath is the advisory lock file under the cron directory.
func (s *Store) JobsLockPath() string {
	return filepath.Join(s.Dir(), ".jobs.lock")
}
