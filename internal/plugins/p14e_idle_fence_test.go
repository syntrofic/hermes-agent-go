package plugins

import (
	"strings"
	"testing"
	"time"
)

func TestIdleTaskFenceStartRecordingClose(t *testing.T) {
	f := NewIdleTaskFence()
	if f.Closed() || !f.AllowStart() || f.StartedCount() != 1 {
		t.Fatal("open start")
	}
	if !f.RecordingOpen() {
		t.Fatal("recording open")
	}
	rec, skip := IdleShouldRecord(f)
	if !rec || skip != "" {
		t.Fatalf("%v %q", rec, skip)
	}

	f.Close(nil)
	if !f.Closed() || f.AllowStart() {
		t.Fatal("closed blocks start")
	}
	if f.RecordingOpen() {
		t.Fatal("recording closed")
	}
	rec, skip = IdleShouldRecord(f)
	if rec || skip != IdleAbandonedStatus() {
		t.Fatalf("%v %q", rec, skip)
	}
	if IdleAbandonedStatus() != "abandoned at shutdown, not recorded" {
		t.Fatal(IdleAbandonedStatus())
	}
}

func TestIdleTaskFenceStopEventAndPollGate(t *testing.T) {
	f := NewIdleTaskFence()
	f.SetStop()
	if !f.Closed() || f.AllowStart() {
		t.Fatal("stop sets closed")
	}
	if !IdlePollBlockedByFence(f) {
		t.Fatal("poll blocked")
	}
	if IdlePollBlockedByFence(nil) {
		t.Fatal("nil fence ok")
	}
	// nil fence always records
	rec, skip := IdleShouldRecord(nil)
	if !rec || skip != "" {
		t.Fatal("nil")
	}
}

func TestIdleShutdownWarningAndClaimAge(t *testing.T) {
	w := IdleShutdownStillRunningWarning([]string{"idle-task-TESTONLY-a", "idle-task-TESTONLY-b"})
	if !strings.Contains(w, "left unrecorded: idle-task-TESTONLY-a, idle-task-TESTONLY-b") {
		t.Fatalf("%q", w)
	}
	if IdleShutdownJoinSeconds != 4.0 || DefaultClaimStaleSeconds != 3600.0 {
		t.Fatal("constants")
	}
	now := time.Unix(10_000, 0).UTC()
	alive := true
	if ClaimAbandonedByAge(now, now.Add(-time.Hour), 3600, &alive) {
		t.Fatal("live owner never abandoned")
	}
	dead := false
	if !ClaimAbandonedByAge(now, now, 3600, &dead) {
		t.Fatal("dead owner")
	}
	// unknown liveness: age decides
	if !ClaimAbandonedByAge(now, now.Add(-3601*time.Second), 3600, nil) {
		t.Fatal("stale")
	}
	if ClaimAbandonedByAge(now, now.Add(-10*time.Second), 3600, nil) {
		t.Fatal("fresh")
	}
}
