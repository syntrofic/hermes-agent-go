package cron

import (
	"context"
	"errors"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/estop"
)

// AdmitFire waits for both the live claim and the ledger insert, then returns
// while the gateway-owned run continues. The last write is conditional on the
// exact same claim and slot, including when the caller retries a timed-out RPC.
func (s *Store) AdmitFire(ctx context.Context, id, occurrence string, runner Runner) (bool, error) {
	if estop.Engaged(s.Home) {
		return false, errors.New("hermes is paused (ESTOP)")
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	job, err := s.Get(id)
	if err != nil {
		return false, err
	}
	slot := JobNextRun(job)
	if !IsDue(job, s.now()) || !IsRunnable(job) {
		return false, nil
	}
	if occurrence != "" && occurrence != slot {
		got, e1 := time.Parse(time.RFC3339Nano, occurrence)
		want, e2 := time.Parse(time.RFC3339Nano, slot)
		if e1 != nil || e2 != nil || !got.Equal(want) {
			return false, nil
		}
	}
	type result struct {
		accepted bool
		err      error
	}
	response := make(chan result, 1)
	go func() {
		admitted := false
		d := dispatch{slot: slot, noAgent: job.NoAgent, schedule: job.Schedule, admitted: func() {
			admitted = true
			response <- result{accepted: true}
		}}
		_, e := s.runLocal(ctx, job, "", runner, &d, false)
		if !admitted {
			response <- result{err: e}
		}
	}()
	select {
	case r := <-response:
		return r.accepted, r.err
	case <-ctx.Done():
		return false, ctx.Err()
	}
}
