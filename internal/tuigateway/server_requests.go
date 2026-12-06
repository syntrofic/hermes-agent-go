package tuigateway

import "sync"

// Minimal official tui_gateway.server_requests for request.answer: pending
// server→client request ids that a client may answer. Full clarify/approval
// parking lands with those namespaces; until then ResolveResponse returns
// false for unknown ids (official: status "expired").

type pendingServerRequest struct {
	result chan map[string]any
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
	return true
}

// RelayComputeHostResponse is the hosted-room compute-host path. Empty until
// that stack lands; official returns false when nothing is waiting there.
func RelayComputeHostResponse(id string, result map[string]any) bool { return false }
