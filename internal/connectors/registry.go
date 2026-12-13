package connectors

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

var registry = struct {
	sync.Mutex
	open map[string]*Operation
}{open: map[string]*Operation{}}

func operationKey(profile, session string) string { return profile + "\x00" + session }

// Open registers one operation per profile and owner. A settled operation may
// be replaced, while a live one is returned so repeated UI requests reissue it.
func Open(operation *Operation) (*Operation, error) {
	registry.Lock()
	defer registry.Unlock()
	key := operationKey(operation.ProfileHome, operation.SessionKey)
	if existing := registry.open[key]; existing != nil && !existing.Settled() {
		if existing.Owner == operation.Owner {
			return existing, nil
		}
		return nil, errors.New("connection operation already open")
	}
	registry.open[key] = operation
	return operation, nil
}

func Close(operation *Operation) {
	registry.Lock()
	defer registry.Unlock()
	key := operationKey(operation.ProfileHome, operation.SessionKey)
	if registry.open[key] == operation {
		delete(registry.open, key)
	}
}

func Current(profile, session string) *Operation {
	registry.Lock()
	defer registry.Unlock()
	operation := registry.open[operationKey(profile, session)]
	if operation == nil || operation.Settled() {
		return nil
	}
	return operation
}

func Get(profile, session, id string) *Operation {
	registry.Lock()
	defer registry.Unlock()
	operation := registry.open[operationKey(profile, session)]
	if operation == nil || operation.Settled() || operation.ID != id {
		return nil
	}
	return operation
}

func GetByID(profile, id string) *Operation {
	registry.Lock()
	defer registry.Unlock()
	for key, operation := range registry.open {
		if len(key) > len(profile) && key[:len(profile)+1] == profile+"\x00" && operation.ID == id && !operation.Settled() {
			return operation
		}
	}
	return nil
}

// FindMatching returns an account operation only when every requested target
// identifies the same account under the same alias and repair id.
func FindMatching(profile string, names []string, alias, repairID string) *Operation {
	registry.Lock()
	defer registry.Unlock()
	for key, operation := range registry.open {
		if !strings.HasPrefix(key, profile+"\x00") || operation.Settled() || operation.Owner.Type != "account" {
			continue
		}
		matched := len(names) > 0
		matchedAll := true
		for _, name := range names {
			target := operation.TargetSnapshot(name)
			if target == nil || strOrEmpty(target["alias"]) != alias || strOrEmpty(target["connection_id"]) != repairID {
				matchedAll = false
				break
			}
		}
		if matched && matchedAll && len(operation.Targets) == len(names) {
			return operation
		}
	}
	return nil
}

// Drive prepares one account operation, then watches the backend until every
// target resolves or the server-owned deadline passes.
func Drive(ctx context.Context, client *Client, operation *Operation, reconnect bool, alias, repairID string, prepared ...func(*Operation)) {
	var once sync.Once
	finishPrepare := func(failed bool) { once.Do(func() { operation.markPrepared(failed) }) }
	defer func() {
		Close(operation)
		finishPrepare(false)
		close(operation.driverDone)
	}()
	reply, err := client.StartConnections(operation.ID, names(operation.Targets), reconnect, alias, repairID)
	if err != nil || reply.Results == nil || len(reply.Results) == 0 {
		for _, target := range operation.Targets {
			_ = operation.Transition(target.Name, "failed", "backend_watcher", map[string]any{"detail": "Connector request failed."})
		}
		operation.Settle("all_resolved", time.Now())
		finishPrepare(true)
		return
	}
	for _, result := range reply.Results {
		target := operation.Target(result.Connector)
		if target == nil {
			continue
		}
		switch result.Status {
		case "active":
			_ = operation.Transition(target.Name, "initiated", "backend_watcher", nil)
			_ = operation.Transition(target.Name, "connected", "backend_watcher", map[string]any{"connection_id": result.ConnectionID})
		case "initiated":
			fields := map[string]any{"detail": firstNonEmpty(result.StatusReason, result.Instruction), "connect_url": result.ConnectURL, "connection_id": result.ConnectionID}
			_ = operation.Transition(target.Name, "initiated", "backend_watcher", fields)
		default:
			_ = operation.Transition(target.Name, "failed", "backend_watcher", map[string]any{"detail": firstNonEmpty(result.StatusReason, result.Instruction, "Connector request failed.")})
		}
	}
	finishPrepare(false)
	for _, callback := range prepared {
		if callback != nil {
			callback(operation)
		}
	}
	if operation.SettleIfResolved(time.Now()) {
		return
	}
	for {
		if operation.Settled() {
			return
		}
		now := time.Now()
		if !now.Before(operation.DeadlineAt) {
			operation.Settle("deadline", now)
			return
		}
		for _, target := range operation.TargetsSnapshot() {
			if operation.Settled() {
				return
			}
			name := strOrEmpty(target["name"])
			state, connectionID, wait := operation.pollState(name)
			if state != "pending" && state != "initiated" || wait > 0 {
				continue
			}
			if connectionID == "" {
				continue
			}
			row, err := client.AccountStatus(connectionID)
			if err != nil {
				if e := statusError(err); e != nil && e.Status == 429 {
					park(operation, time.Now().Add(e.RetryAfter))
					break
				}
				continue
			}
			applyAccount(operation, name, row)
		}
		if operation.SettleIfResolved(time.Now()) || operation.Settled() {
			return
		}
		next := time.Now().Add(time.Second)
		operation.WaitWake(next)
		select {
		case <-ctx.Done():
			operation.Settle("interrupt", time.Now())
			return
		default:
		}
	}
}

func names(targets []*Target) []string {
	out := make([]string, 0, len(targets))
	for _, target := range targets {
		out = append(out, target.Name)
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func park(operation *Operation, until time.Time) {
	operation.mu.Lock()
	defer operation.mu.Unlock()
	for _, target := range operation.Targets {
		if target.State == "pending" || target.State == "initiated" {
			target.nextReadAt = until
		}
	}
}

func (o *Operation) pollState(name string) (state, connectionID string, wait time.Duration) {
	o.mu.Lock()
	defer o.mu.Unlock()
	target := o.Target(name)
	if target == nil {
		return "", "", 0
	}
	return target.State, target.ConnectionID, time.Until(target.nextReadAt)
}

func applyAccount(operation *Operation, name string, row Account) {
	operation.mu.Lock()
	target := operation.Target(name)
	state := ""
	if target != nil {
		state = target.State
	}
	operation.mu.Unlock()
	if target == nil || state != "pending" && state != "initiated" {
		return
	}
	var to, actor string
	switch row.Status {
	case "active":
		to, actor = "connected", "backend_watcher"
	case "failed", "revoked", "inactive":
		to, actor = "failed", "backend_watcher"
	case "expired":
		to, actor = "expired", "clock"
	default:
		return
	}
	if state == "pending" {
		_ = operation.Transition(target.Name, "initiated", "backend_watcher", nil)
	}
	fields := map[string]any{"connection_id": row.ConnectionID}
	if row.StatusReason != nil {
		fields["detail"] = *row.StatusReason
	}
	_ = operation.Transition(target.Name, to, actor, fields)
}

// Respond applies only user-safe answers. Credentials are deliberately not
// persisted in operation snapshots.
func Respond(operation *Operation, targets []map[string]any, settledBy, said string, now time.Time) (bool, error) {
	if settledBy != "" && settledBy != "continue" && settledBy != "all_resolved" && settledBy != "deadline" && settledBy != "interrupt" {
		return false, ErrIllegalTransition
	}
	for _, answer := range targets {
		name, _ := answer["name"].(string)
		status, _ := answer["status"].(string)
		if status != "approved" && status != "skipped" {
			return false, ErrIllegalTransition
		}
		target := operation.Target(name)
		if target == nil {
			return false, ErrUnknownTarget
		}
		if status == "skipped" {
			if err := operation.Transition(name, "skipped", "user", nil); err != nil && !errors.Is(err, ErrOperationSettled) {
				return false, err
			}
		}
	}
	if settledBy == "continue" {
		operation.Settle("continue", now)
	}
	settled := operation.SettleIfResolved(now)
	if settled || operation.Settled() {
		Close(operation)
	}
	return settled, nil
}

func strOrEmpty(value any) string {
	text, _ := value.(string)
	return text
}
