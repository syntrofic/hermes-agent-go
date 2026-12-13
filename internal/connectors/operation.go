package connectors

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

const OperationDeadline = 600 * time.Second

var (
	ErrUnknownTarget     = errors.New("unknown connection target")
	ErrIllegalTransition = errors.New("illegal connection transition")
	ErrOperationSettled  = errors.New("connection operation has settled")
)

type Target struct {
	Name         string         `json:"name"`
	Kind         string         `json:"kind"`
	Action       string         `json:"action"`
	State        string         `json:"state"`
	Resolved     bool           `json:"resolved"`
	Detail       string         `json:"detail,omitempty"`
	Instructions string         `json:"instructions,omitempty"`
	ConnectURL   string         `json:"connect_url,omitempty"`
	ConnectionID string         `json:"connection_id,omitempty"`
	Attempt      string         `json:"attempt,omitempty"`
	Alias        string         `json:"alias,omitempty"`
	Phase        string         `json:"phase,omitempty"`
	Extra        map[string]any `json:"-"`
	nextReadAt   time.Time
}

func (t *Target) snapshot() map[string]any {
	out := map[string]any{"name": t.Name, "kind": t.Kind, "action": t.Action, "state": t.State, "resolved": t.resolved()}
	if t.Detail != "" {
		out["detail"] = t.Detail
	}
	if t.Instructions != "" {
		out["instructions"] = t.Instructions
	}
	if t.ConnectURL != "" {
		out["connect_url"] = t.ConnectURL
	}
	if t.ConnectionID != "" {
		out["connection_id"] = t.ConnectionID
	}
	if t.Attempt != "" {
		out["attempt"] = t.Attempt
	}
	if t.Alias != "" {
		out["alias"] = t.Alias
	}
	if t.Phase != "" && t.State == "initiated" {
		out["phase"] = t.Phase
	}
	for key, value := range t.Extra {
		out[key] = value
	}
	return out
}

func (t *Target) resolved() bool {
	if t.Kind == "plugin" || t.Kind == "skill" {
		return t.State == "connected" || t.State == "skipped" || t.State == "failed"
	}
	return t.State == "connected" || t.State == "skipped"
}

type Change struct {
	Target string
	From   string
	To     string
	Actor  string
	Detail string
}

var operationSequence atomic.Uint64

type Operation struct {
	ID          string
	ProfileHome string
	SessionKey  string
	Owner       Owner
	CreatedAt   time.Time
	DeadlineAt  time.Time
	Seq         int
	Targets     []*Target

	mu            sync.Mutex
	settledAt     time.Time
	settledBy     string
	frozen        map[string]any
	wake          chan struct{}
	onChange      func(*Operation, *Change, map[string]any)
	started       bool
	prepareDone   chan struct{}
	prepareFailed bool
	driverDone    chan struct{}
}

type Owner struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id,omitempty"`
}

func NewOperation(profile, session string, owner Owner, targets []*Target, now time.Time) *Operation {
	wake := make(chan struct{}, 1)
	return &Operation{ID: randomID(), ProfileHome: profile, SessionKey: session, Owner: owner, CreatedAt: now, DeadlineAt: now.Add(OperationDeadline), Seq: 1, Targets: targets, wake: wake, prepareDone: make(chan struct{}), driverDone: make(chan struct{})}
}

func randomID() string {
	return fmt.Sprintf("%012x", operationSequence.Add(1))
}

func (o *Operation) OnChange(hook func(*Operation, *Change, map[string]any)) {
	o.mu.Lock()
	o.onChange = hook
	o.mu.Unlock()
}

func (o *Operation) Target(name string) *Target {
	for _, target := range o.Targets {
		if target.Name == name {
			return target
		}
	}
	return nil
}

func (o *Operation) target(name string) *Target {
	return o.Target(name)
}

func allowed(kind, from, to string) bool {
	if kind == "plugin" || kind == "skill" {
		kind = "mcp"
	}
	switch from {
	case "pending":
		return to == "initiated" || to == "failed" || to == "skipped"
	case "initiated":
		return to == "connected" || to == "failed" || to == "expired" && kind == "connector" || to == "skipped"
	case "failed":
		return to == "initiated" || to == "skipped"
	case "expired":
		return to == "initiated" || to == "skipped"
	}
	return false
}

func (o *Operation) Transition(name, to, actor string, fields map[string]any) error {
	o.mu.Lock()
	if o.settledAt.IsZero() == false {
		o.mu.Unlock()
		return ErrOperationSettled
	}
	target := o.Target(name)
	if target == nil {
		o.mu.Unlock()
		return ErrUnknownTarget
	}
	if target.State == to {
		o.mu.Unlock()
		return nil
	}
	if !allowed(target.Kind, target.State, to) {
		o.mu.Unlock()
		return ErrIllegalTransition
	}
	// Only the backend may witness an outcome. A user can start a retry and
	// skip an unresolved row, never claim connected or failed.
	if actor == "user" && to != "skipped" && to != "initiated" || actor != "user" && actor != "backend_watcher" && actor != "clock" {
		o.mu.Unlock()
		return ErrIllegalTransition
	}
	if to == "expired" && actor != "clock" {
		o.mu.Unlock()
		return ErrIllegalTransition
	}
	change := &Change{Target: name, From: target.State, To: to, Actor: actor}
	target.State = to
	for key, value := range fields {
		switch key {
		case "detail":
			target.Detail, _ = value.(string)
		case "instructions":
			target.Instructions, _ = value.(string)
		case "connect_url":
			target.ConnectURL, _ = value.(string)
		case "connection_id":
			target.ConnectionID, _ = value.(string)
		case "attempt":
			target.Attempt, _ = value.(string)
		case "phase":
			target.Phase, _ = value.(string)
		default:
			if target.Extra == nil {
				target.Extra = map[string]any{}
			}
			target.Extra[key] = value
		}
	}
	change.Detail = target.Detail
	snapshot := o.bumpLocked()
	hook := o.onChange
	o.mu.Unlock()
	o.signal()
	if hook != nil {
		hook(o, change, snapshot)
	}
	return nil
}

func (o *Operation) Refresh(name, detail, connectURL, actor string) error {
	o.mu.Lock()
	if !o.settledAt.IsZero() {
		o.mu.Unlock()
		return ErrOperationSettled
	}
	target := o.Target(name)
	if target == nil {
		o.mu.Unlock()
		return ErrUnknownTarget
	}
	target.Detail, target.ConnectURL, target.Phase = detail, connectURL, ""
	change := &Change{Target: name, From: target.State, To: target.State, Actor: actor, Detail: detail}
	snapshot := o.bumpLocked()
	hook := o.onChange
	o.mu.Unlock()
	o.signal()
	if hook != nil {
		hook(o, change, snapshot)
	}
	return nil
}

func (o *Operation) bumpLocked() map[string]any {
	if o.frozen == nil {
		o.Seq++
	}
	return o.snapshotLocked()
}

func (o *Operation) snapshotLocked() map[string]any {
	out := map[string]any{"op_id": o.ID, "seq": o.Seq, "deadline_at": float64(o.DeadlineAt.UnixNano()) / 1e9, "settled": !o.settledAt.IsZero()}
	if o.settledAt.IsZero() {
		out["settled_at"], out["settled_by"] = nil, nil
	} else {
		out["settled_at"], out["settled_by"] = float64(o.settledAt.UnixNano())/1e9, o.settledBy
	}
	targets := make([]any, 0, len(o.Targets))
	for _, target := range o.Targets {
		targets = append(targets, target.snapshot())
	}
	out["targets"] = targets
	return out
}

func (o *Operation) Snapshot() map[string]any {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.snapshotLocked()
}

func (o *Operation) Settled() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return !o.settledAt.IsZero()
}

func (o *Operation) Settle(by string, now time.Time) bool {
	o.mu.Lock()
	if !o.settledAt.IsZero() {
		o.mu.Unlock()
		return false
	}
	o.settledAt, o.settledBy = now, by
	for _, target := range o.Targets {
		if !target.resolved() {
			target.State = "not_connected"
		}
	}
	o.frozen = o.bumpLocked()
	snapshot := cloneMap(o.frozen)
	hook := o.onChange
	o.mu.Unlock()
	o.signal()
	if hook != nil {
		hook(o, nil, snapshot)
	}
	return true
}

func (o *Operation) SettleIfResolved(now time.Time) bool {
	o.mu.Lock()
	all := len(o.Targets) > 0
	for _, target := range o.Targets {
		all = all && target.resolved()
	}
	o.mu.Unlock()
	return all && o.Settle("all_resolved", now)
}

func (o *Operation) Wake() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

func (o *Operation) signal() { o.Wake() }

func (o *Operation) WaitWake(until time.Time) bool {
	o.mu.Lock()
	if !o.settledAt.IsZero() {
		o.mu.Unlock()
		return false
	}
	o.mu.Unlock()
	wait := time.Until(until)
	if wait <= 0 {
		return true
	}
	select {
	case <-o.wake:
		return true
	case <-time.After(wait):
		return true
	}
}

func (o *Operation) PrepareDone() <-chan struct{} { return o.prepareDone }
func (o *Operation) DriverDone() <-chan struct{}  { return o.driverDone }

func (o *Operation) markPrepared(failed bool) {
	o.mu.Lock()
	if !o.started {
		o.started = true
		o.prepareFailed = failed
		close(o.prepareDone)
	}
	o.mu.Unlock()
}

func (o *Operation) Prepared() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.started && !o.prepareFailed
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func (o *Operation) TargetsSnapshot() []map[string]any {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]map[string]any, 0, len(o.Targets))
	for _, target := range o.Targets {
		out = append(out, target.snapshot())
	}
	return out
}

// RequestPayload is the card-opening snapshot. The deadline belongs to the
// server and survives reconnects and repeated connection.request events.
func (o *Operation) RequestPayload() map[string]any {
	o.mu.Lock()
	defer o.mu.Unlock()
	payload := o.snapshotLocked()
	delete(payload, "settled")
	delete(payload, "settled_at")
	delete(payload, "settled_by")
	payload["timeout_seconds"] = OperationDeadline.Seconds()
	return payload
}

// TargetSnapshot returns a target through the operation lock. Callers must
// never hold Target pointers across backend reads without this snapshot.
func (o *Operation) TargetSnapshot(name string) map[string]any {
	o.mu.Lock()
	defer o.mu.Unlock()
	target := o.Target(name)
	if target == nil {
		return nil
	}
	return target.snapshot()
}
