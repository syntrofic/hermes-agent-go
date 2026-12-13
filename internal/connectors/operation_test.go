package connectors

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func testOperation(profile, session string) *Operation {
	return NewOperation(profile, session, Owner{Type: "session", SessionID: session}, []*Target{
		{Name: "gmail", Kind: "connector", Action: "connect", State: "pending"},
		{Name: "notion", Kind: "connector", Action: "connect", State: "pending"},
	}, time.Now())
}

func TestOperationTransitionsAndSettlementFreeze(t *testing.T) {
	now := time.Date(2026, 12, 13, 1, 2, 3, 0, time.UTC)
	op := testOperation("/profile-a", "session-a")
	op.DeadlineAt = now.Add(OperationDeadline)
	if got := op.Snapshot()["seq"]; got != 1 {
		t.Fatalf("initial seq = %v", got)
	}
	if err := op.Transition("gmail", "connected", "user", nil); !errors.Is(err, ErrIllegalTransition) {
		t.Fatalf("user claimed an outcome: %v", err)
	}
	if err := op.Transition("gmail", "initiated", "backend_watcher", map[string]any{"connect_url": "https://connect.example/gmail", "connection_id": "ca_1"}); err != nil {
		t.Fatal(err)
	}
	if err := op.Transition("gmail", "connected", "backend_watcher", nil); err != nil {
		t.Fatal(err)
	}
	if err := op.Transition("notion", "failed", "backend_watcher", map[string]any{"detail": "temporary"}); err != nil {
		t.Fatal(err)
	}
	if err := op.Transition("notion", "skipped", "user", nil); err != nil {
		t.Fatal(err)
	}
	settled, err := Respond(op, nil, "", "", now.Add(time.Second))
	if err != nil || !settled || !op.Settled() {
		t.Fatalf("settlement = %v, %v", settled, err)
	}
	frozen := op.Snapshot()
	if frozen["settled_at"] != float64(now.Add(time.Second).UnixNano())/1e9 || frozen["settled_by"] != "all_resolved" {
		t.Fatalf("settlement snapshot = %#v", frozen)
	}
	if err := op.Transition("gmail", "failed", "backend_watcher", nil); !errors.Is(err, ErrOperationSettled) {
		t.Fatalf("transition after settlement = %v", err)
	}
	if err := op.Refresh("gmail", "changed", "https://connect.example/other", "backend_watcher"); !errors.Is(err, ErrOperationSettled) {
		t.Fatalf("refresh after settlement = %v", err)
	}
	if got := op.Snapshot(); got["seq"] != frozen["seq"] || got["settled_at"] != frozen["settled_at"] {
		t.Fatalf("frozen snapshot changed: %#v", got)
	}
}

func TestRespondContinueAndSkipFailedTarget(t *testing.T) {
	now := time.Now()
	op := testOperation("/profile-a", "session-a")
	if err := op.Transition("gmail", "failed", "backend_watcher", nil); err != nil {
		t.Fatal(err)
	}
	if err := op.Transition("gmail", "skipped", "user", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := Respond(op, nil, "continue", "done", now); err != nil {
		t.Fatal(err)
	}
	if !op.Settled() || op.Snapshot()["settled_by"] != "continue" {
		t.Fatalf("continue snapshot = %#v", op.Snapshot())
	}
}

func TestOperationConcurrentSnapshotAndTransitions(t *testing.T) {
	op := testOperation("/profile-race", "session-race")
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				_ = op.Snapshot()
				_ = op.RequestPayload()
				_ = op.TargetSnapshot("gmail")
				if worker == 0 {
					_ = op.Transition("gmail", "initiated", "backend_watcher", map[string]any{"phase": "opening"})
				}
			}
		}(worker)
	}
	wg.Wait()
	op.Settle("deadline", time.Now())
	if !op.Settled() || op.Snapshot()["settled_by"] != "deadline" {
		t.Fatalf("deadline settlement = %#v", op.Snapshot())
	}
}

func TestRegistryIsolatesProfilesAndAccountIdentity(t *testing.T) {
	a, b := testOperation("/profile-a", "session-a"), testOperation("/profile-b", "session-a")
	if _, err := Open(a); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(b); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Close(a); Close(b) })
	if Current("/profile-a", "session-a") != a || Current("/profile-b", "session-a") != b {
		t.Fatal("registry crossed profiles")
	}
	if got := Get("/profile-a", "session-a", b.ID); got != nil {
		t.Fatal("operation id crossed profiles")
	}
	account := NewOperation("/profile-a", "account:test", Owner{Type: "account"}, []*Target{{Name: "gmail", Kind: "connector", Action: "connect", State: "pending", Alias: "work"}}, time.Now())
	if _, err := Open(account); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Close(account) })
	if FindMatching("/profile-a", []string{"gmail"}, "work", "") != account || FindMatching("/profile-a", []string{"gmail"}, "home", "") != nil || FindMatching("/profile-b", []string{"gmail"}, "work", "") != nil {
		t.Fatal("account operation matching crossed identity or profile")
	}
}
