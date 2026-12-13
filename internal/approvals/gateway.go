package approvals

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
)

// ErrUnanswered distinguishes a timeout or withdrawal from a human refusal.
var ErrUnanswered = errors.New("approval was not answered")

// Request is the client-safe approval payload defined by ApprovalRequestParams.
type Request struct {
	RequestID      string   `json:"request_id"`
	Command        string   `json:"command"`
	Description    string   `json:"description"`
	PatternKey     string   `json:"pattern_key"`
	PatternKeys    []string `json:"pattern_keys"`
	AllowPermanent bool     `json:"allow_permanent"`
	AllowSession   bool     `json:"allow_session"`
	SmartDenied    bool     `json:"smart_denied"`
	ToolName       string   `json:"tool_name"`
	Kind           string   `json:"kind,omitempty"`
	Path           string   `json:"path,omitempty"`
	Access         string   `json:"access,omitempty"`
	Host           string   `json:"host,omitempty"`
	Label          string   `json:"label,omitempty"`
	Risk           string   `json:"risk,omitempty"`
	Surface        string   `json:"surface,omitempty"`
}

// Snapshot adds the renderer's precomputed choice list.
type Snapshot struct {
	Request
	Choices []string `json:"choices"`
}

// Decision is committed under the queue lock before waiters are released.
type Decision struct {
	Choice   string
	Reason   string
	Answered bool
}

type entry struct {
	request Request
	choice  string
	reason  string
	done    chan struct{}
	once    sync.Once
	settle  func(string)
}

var gateway = struct {
	sync.Mutex
	queues map[string][]*entry
}{queues: map[string][]*entry{}}

// CanonicalChoice follows approval.gate.canonical_approval_choice. Unknown
// values remain unknown so callers can fail closed instead of widening scope.
func CanonicalChoice(value string) string {
	switch value {
	case "approve", "approved", "allow":
		return "once"
	default:
		return value
	}
}

// RequestSnapshot copies a request and computes the exact offered choices.
func RequestSnapshot(request Request) Snapshot {
	if request.RequestID == "" {
		request.RequestID = uuid.NewString()
	}
	if request.PatternKeys == nil {
		request.PatternKeys = []string{request.PatternKey}
	}
	choices := []string{"once"}
	if !request.SmartDenied && request.AllowSession {
		choices = append(choices, "session")
		if request.AllowPermanent {
			choices = append(choices, "always")
		}
	}
	choices = append(choices, "deny")
	return Snapshot{Request: request, Choices: choices}
}

// Enqueue publishes one pending approval. Identical in-flight requests
// coalesce, matching the upstream identity/pattern-key rule.
func Enqueue(profile, sessionID string, request Request) *entry {
	key := sessionKey(profile, sessionID)
	gateway.Lock()
	defer gateway.Unlock()
	if request.RequestID == "" {
		request.RequestID = uuid.NewString()
	}
	if request.PatternKeys == nil {
		request.PatternKeys = []string{request.PatternKey}
	}
	for _, existing := range gateway.queues[key] {
		if existing.request.RequestID == request.RequestID ||
			existing.request.Command == request.Command && equalKeys(existing.request.PatternKeys, request.PatternKeys) {
			return existing
		}
	}
	e := &entry{request: request, done: make(chan struct{})}
	gateway.queues[key] = append(gateway.queues[key], e)
	return e
}

func equalKeys(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (e *entry) RequestID() string { return e.request.RequestID }

// Snapshot returns the canonical request after coalescing.
func (e *entry) Snapshot() Snapshot { return RequestSnapshot(e.request) }

// Result returns an already committed outcome without waiting.
func (e *entry) Result() (Decision, bool) {
	gateway.Lock()
	defer gateway.Unlock()
	return Decision{Choice: e.choice, Reason: e.reason, Answered: e.choice != ""}, e.choice != ""
}

// SetSettle attaches the surface withdrawal hook. It runs once outside the
// queue lock when another surface resolves or releases this request.
func (e *entry) SetSettle(callback func(string)) {
	gateway.Lock()
	if e.choice != "" {
		reason := "resolved"
		gateway.Unlock()
		callback(reason)
		return
	}
	e.settle = callback
	gateway.Unlock()
}

// Wait blocks until a decision or the caller's context ends. A timeout is
// unresolved and never masquerades as deny.
func (e *entry) Wait(ctx context.Context, timeout time.Duration) (Decision, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	select {
	case <-e.done:
		gateway.Lock()
		decision := Decision{Choice: e.choice, Reason: e.reason, Answered: e.choice != ""}
		gateway.Unlock()
		return decision, nil
	case <-ctx.Done():
		return Decision{}, ctx.Err()
	}
}

// List returns replay-safe snapshots in FIFO order.
func List(profile, sessionID string) []Snapshot {
	gateway.Lock()
	defer gateway.Unlock()
	entries := gateway.queues[sessionKey(profile, sessionID)]
	out := make([]Snapshot, 0, len(entries))
	for _, e := range entries {
		out = append(out, RequestSnapshot(e.request))
	}
	return out
}

// Received acknowledges only a request that is still pending.
func Received(profile, sessionID, requestID string) bool {
	gateway.Lock()
	defer gateway.Unlock()
	for _, e := range gateway.queues[sessionKey(profile, sessionID)] {
		if e.request.RequestID == requestID {
			return true
		}
	}
	return false
}

// Resolve commits a choice before waking any waiter. request_id selects one
// entry, all selects the queue, and neither selects the oldest.
func Resolve(profile, sessionID, choice, requestID string, all bool, reason string) int {
	choice = CanonicalChoice(choice)
	if choice == "" {
		choice = "deny"
	}
	key := sessionKey(profile, sessionID)
	gateway.Lock()
	queue := gateway.queues[key]
	var targets []*entry
	switch {
	case requestID != "":
		for i, e := range queue {
			if e.request.RequestID == requestID {
				targets = append(targets, e)
				queue = append(queue[:i], queue[i+1:]...)
				break
			}
		}
	case all:
		targets = append(targets, queue...)
		queue = nil
	default:
		if len(queue) > 0 {
			targets = append(targets, queue[0])
			queue = queue[1:]
		}
	}
	if len(queue) == 0 {
		delete(gateway.queues, key)
	} else {
		gateway.queues[key] = queue
	}
	for _, e := range targets {
		e.choice, e.reason = choice, reason
		e.once.Do(func() { close(e.done) })
	}
	callbacks := takeSettleCallbacks(targets)
	gateway.Unlock()
	for _, callback := range callbacks {
		callback("resolved")
	}
	return len(targets)
}

// Withdraw removes unanswered entries and wakes their waiters without a choice.
func Withdraw(profile, sessionID, requestID string) int {
	key := sessionKey(profile, sessionID)
	gateway.Lock()
	queue := gateway.queues[key]
	kept := queue[:0]
	var targets []*entry
	for _, e := range queue {
		if requestID == "" || e.request.RequestID == requestID {
			targets = append(targets, e)
		} else {
			kept = append(kept, e)
		}
	}
	if len(kept) == 0 {
		delete(gateway.queues, key)
	} else {
		gateway.queues[key] = kept
	}
	for _, e := range targets {
		e.once.Do(func() { close(e.done) })
	}
	callbacks := takeSettleCallbacks(targets)
	gateway.Unlock()
	for _, callback := range callbacks {
		callback("session_closed")
	}
	return len(targets)
}

func takeSettleCallbacks(targets []*entry) []func(string) {
	callbacks := []func(string){}
	for _, e := range targets {
		if e.settle != nil {
			callbacks = append(callbacks, e.settle)
			e.settle = nil
		}
	}
	return callbacks
}

// ReleaseSession withdraws every unanswered request owned by a conversation.
func ReleaseSession(profile, sessionID string) {
	Withdraw(profile, sessionID, "")
}

// PendingCount includes every profile for backend idle-state checks.
func PendingCount() int {
	gateway.Lock()
	defer gateway.Unlock()
	total := 0
	for _, queue := range gateway.queues {
		total += len(queue)
	}
	return total
}

// FindRequest locates a pending request across profiles for stale runtime-ID
// recovery. A request id is globally unique, so no client-selected profile is
// needed to find its owner.
func FindRequest(requestID string) (profile, sessionID string, ok bool) {
	gateway.Lock()
	defer gateway.Unlock()
	keys := make([]string, 0, len(gateway.queues))
	for key := range gateway.queues {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		for _, e := range gateway.queues[key] {
			if e.request.RequestID == requestID {
				return splitSessionKey(key)
			}
		}
	}
	return "", "", false
}

func splitSessionKey(key string) (string, string, bool) {
	for i := 0; i < len(key); i++ {
		if key[i] == 0 {
			return key[:i], key[i+1:], true
		}
	}
	return "", "", false
}

func (e *entry) String() string {
	return fmt.Sprintf("approval %s", e.request.RequestID)
}
