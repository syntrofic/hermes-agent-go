package cron

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// JobsLockTimeout is official _JOBS_LOCK_TIMEOUT_SECONDS (bounded flock wait).
const JobsLockTimeout = 15 * time.Second

var jobsFileMu sync.Mutex

// Per-goroutine lock depth (official threading.local `_jobs_lock_state.depth`).
// Nesting reuses the held in-process mutex + flock; only the outermost
// acquisition takes / releases them.
var jobsLockDepth sync.Map // goid(int64) -> int

func goroutineID() int64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	// "goroutine 123 [running]..."
	s := string(buf[:n])
	s = strings.TrimPrefix(s, "goroutine ")
	if i := strings.IndexByte(s, ' '); i > 0 {
		s = s[:i]
	}
	id, _ := strconv.ParseInt(s, 10, 64)
	return id
}

func jobsLockDepthGet() int {
	v, _ := jobsLockDepth.Load(goroutineID())
	if v == nil {
		return 0
	}
	return v.(int)
}

func jobsLockDepthSet(d int) {
	id := goroutineID()
	if d <= 0 {
		jobsLockDepth.Delete(id)
		return
	}
	jobsLockDepth.Store(id, d)
}

// WithJobsLock serializes a load→modify→save critical section the way official
// `_jobs_lock` does: an in-process mutex plus a cross-process flock on
// `<cron dir>/.jobs.lock`. Nested calls on the same goroutine reuse the held
// lock (official thread-local depth). On flock timeout or unavailable flock,
// it degrades to in-process-only locking so the scheduler stays alive (#60703).
//
// TickExec and every mutating helper that must compose with the raw jobs.json
// API MUST go through this lock — do not invent a second lock scheme.
func (s *Store) WithJobsLock(fn func() error) error {
	depth := jobsLockDepthGet()
	if depth > 0 {
		jobsLockDepthSet(depth + 1)
		defer jobsLockDepthSet(depth)
		return fn()
	}

	jobsFileMu.Lock()
	defer jobsFileMu.Unlock()

	jobsLockDepthSet(1)
	defer jobsLockDepthSet(0)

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

// JobsLockDepth reports the current goroutine's WithJobsLock nesting depth
// (0 = unlocked). Test / diagnostics only.
func JobsLockDepth() int { return jobsLockDepthGet() }
