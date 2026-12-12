package tuigateway

import (
	"fmt"
	"sync"
)

// Minimal official tui_gateway.server_requests for request.answer + clarify.lock.
// Full clarify/approval parking grows here; ResolveResponse returns false for
// unknown ids (official: status "expired").

type pendingServerRequest struct {
	result chan map[string]any
	// Batch clarify (clarify.lock): question ids and locked answers so far.
	qids   []string
	locked map[string]any // string or nil (skipped)
	done   chan struct{}
}

var (
	serverReqMu sync.Mutex
	serverReqs  = map[string]*pendingServerRequest{}
)

// ParkServerRequest registers an open server→client request id (tests / later
// clarify/approval). The waiter receives the client's result object.
func ParkServerRequest(id string) <-chan map[string]any {
	ch := make(chan map[string]any, 1)
	serverReqMu.Lock()
	serverReqs[id] = &pendingServerRequest{result: ch}
	serverReqMu.Unlock()
	return ch
}

// ParkClarifyBatch registers an open batch-clarify request for clarify.lock.
// qids is the full question id list (order preserved).
func ParkClarifyBatch(id string, qids []string) {
	serverReqMu.Lock()
	serverReqs[id] = &pendingServerRequest{
		result: make(chan map[string]any, 1),
		qids:   append([]string(nil), qids...),
		locked: map[string]any{},
		done:   make(chan struct{}),
	}
	serverReqMu.Unlock()
}

// LockAnswer is official server_requests.lock_answer. Returns remaining question
// ids (non-nil, possibly empty after the last lock); nil slice when the request
// is gone (expired). Unknown question_id → error with official typography.
func LockAnswer(requestID, questionID string, answer any) (remaining []string, err error) {
	serverReqMu.Lock()
	req := serverReqs[requestID]
	if req == nil || req.qids == nil {
		serverReqMu.Unlock()
		return nil, nil
	}
	found := false
	for _, q := range req.qids {
		if q == questionID {
			found = true
			break
		}
	}
	if !found {
		serverReqMu.Unlock()
		return nil, fmt.Errorf("unknown question_id '%s'", questionID)
	}
	req.locked[questionID] = answer
	for _, q := range req.qids {
		if _, ok := req.locked[q]; !ok {
			remaining = append(remaining, q)
		}
	}
	if remaining == nil {
		remaining = []string{} // last lock: empty remaining, not expired
	}
	var settled map[string]any
	if len(remaining) == 0 {
		settled = map[string]any{"answers": copyAnswers(req.locked), "outcome": "submitted"}
		delete(serverReqs, requestID)
	}
	done := req.done
	resultCh := req.result
	serverReqMu.Unlock()
	if settled != nil {
		select {
		case resultCh <- settled:
		default:
		}
		if done != nil {
			select {
			case <-done:
			default:
				close(done)
			}
		}
	}
	return remaining, nil
}

func copyAnswers(locked map[string]any) map[string]any {
	out := make(map[string]any, len(locked))
	for k, v := range locked {
		out[k] = v
	}
	return out
}

// ResolveResponse is official server_requests.resolve_response: true when id
// was pending and the result was delivered (or the waiter had already gone).
func ResolveResponse(id string, result map[string]any) bool {
	serverReqMu.Lock()
	p, ok := serverReqs[id]
	if ok {
		delete(serverReqs, id)
	}
	serverReqMu.Unlock()
	if !ok {
		return false
	}
	select {
	case p.result <- result:
	default:
	}
	if p.done != nil {
		select {
		case <-p.done:
		default:
			close(p.done)
		}
	}
	return true
}

// RelayComputeHostResponse is the hosted-room compute-host path. Empty until
// that stack lands; official returns false when nothing is waiting there.
func RelayComputeHostResponse(id string, result map[string]any) bool { return false }

// ResetServerRequests clears pending state (tests).
func ResetServerRequests() {
	serverReqMu.Lock()
	serverReqs = map[string]*pendingServerRequest{}
	serverReqMu.Unlock()
}
