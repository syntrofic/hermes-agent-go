package plugins

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// IdleShutdownJoinSeconds is official SHUTDOWN_JOIN_SECONDS.
const IdleShutdownJoinSeconds = 4.0

// IdleAbandonedStatus is the status string when a run finishes after the fence closed.
func IdleAbandonedStatus() string {
	return "abandoned at shutdown, not recorded"
}

// IdleShutdownStillRunningWarning is official close() warning typography.
func IdleShutdownStillRunningWarning(workerNames []string) string {
	return fmt.Sprintf("Idle task run(s) still going at shutdown, left unrecorded: %s",
		strings.Join(workerNames, ", "))
}

// IdleTaskFence is a pure in-process fence matching official IdleTaskFence
// start/recording/close semantics without starting OS threads or writing state.
type IdleTaskFence struct {
	mu      sync.Mutex
	closed  bool
	stopSet bool // injected external stop (tests set via SetStop)
	started int  // logical starts allowed under the fence
}

// NewIdleTaskFence creates an open fence.
func NewIdleTaskFence() *IdleTaskFence {
	return &IdleTaskFence{}
}

// SetStop marks the external stop event as set (official stop.is_set()).
func (f *IdleTaskFence) SetStop() {
	f.mu.Lock()
	f.stopSet = true
	f.mu.Unlock()
}

// Closed is official IdleTaskFence.closed.
func (f *IdleTaskFence) Closed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed || f.stopSet
}

// AllowStart is official start() without spawning a worker: false once closed.
func (f *IdleTaskFence) AllowStart() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed || f.stopSet {
		return false
	}
	f.started++
	return true
}

// RecordingOpen is official recording() yield: false once closed (record nothing).
func (f *IdleTaskFence) RecordingOpen() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !(f.closed || f.stopSet)
}

// Close marks the fence closed. Returns true (no live workers in this stub).
// timeout is accepted for signature parity; no join is performed.
func (f *IdleTaskFence) Close(timeout *float64) bool {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	_ = timeout
	return true
}

// StartedCount is how many AllowStart calls succeeded (test/helper).
func (f *IdleTaskFence) StartedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.started
}

// IdleShouldRecord decides whether a finished run should persist state:
// no fence → record; open fence → record; closed fence → abandon.
func IdleShouldRecord(fence *IdleTaskFence) (record bool, statusIfSkip string) {
	if fence == nil {
		return true, ""
	}
	if fence.RecordingOpen() {
		return true, ""
	}
	return false, IdleAbandonedStatus()
}

// IdlePollBlockedByFence is the _run_one gate: closed fence → nothing starts.
func IdlePollBlockedByFence(fence *IdleTaskFence) bool {
	return fence != nil && fence.Closed()
}

// ClaimAbandonedByAge is a fixture-only reading of official _abandoned when
// owner liveness is unknown: mtime older than staleSeconds → abandoned.
// Does not touch the filesystem.
func ClaimAbandonedByAge(now, mtime time.Time, staleSeconds float64, ownerAlive *bool) bool {
	if ownerAlive != nil {
		return !*ownerAlive
	}
	return now.Sub(mtime).Seconds() > staleSeconds
}

// DefaultClaimStaleSeconds mirrors agent.idle_schedule.CLAIM_STALE_SECONDS when present.
const DefaultClaimStaleSeconds = 3600.0
