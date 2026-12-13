package tuigateway

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"sync"
	"time"
)

const (
	// NotShownCode is the renderer's response when no window shows this chat.
	NotShownCode = 4404
	// NotShownMessage is the official actionable refusal.
	NotShownMessage = "No Hermes Desktop window is showing this chat, so its preview, terminal and tour are out of reach. Ask the user to open this chat in the Desktop app, then retry."
)

type pendingServerRequest struct {
	id, sid, method string
	params          map[string]any
	replayable      bool
	createdAt       time.Time
	sequence        uint64
	result          map[string]any
	resultChannel   chan map[string]any
	answered        bool
	settled         bool
	done            chan struct{}
	qids            []string
	locked          map[string]any
	owner           *transport
	targets         []*transport
	declined        map[*transport]struct{}
	writing         bool
	withdrawn       string
}

func (r *pendingServerRequest) frame() map[string]any {
	params := map[string]any{"session_id": r.sid}
	for key, value := range r.params {
		params[key] = value
	}
	return map[string]any{"jsonrpc": "2.0", "id": r.id, "method": r.method, "params": params}
}

func (r *pendingServerRequest) snapshot() map[string]any {
	params := map[string]any{"session_id": r.sid}
	for key, value := range r.params {
		params[key] = value
	}
	if len(r.locked) > 0 {
		params["answers"] = copyAnswers(r.locked)
	}
	return map[string]any{"id": r.id, "method": r.method, "params": params}
}

var (
	serverReqMu       sync.Mutex
	serverReqs        = map[string]*pendingServerRequest{}
	serverReqSequence uint64
)

// ParkServerRequest registers an open request for request.answer compatibility.
func ParkServerRequest(id string) <-chan map[string]any {
	ch := make(chan map[string]any, 1)
	serverReqMu.Lock()
	serverReqSequence++
	serverReqs[id] = &pendingServerRequest{id: id, resultChannel: ch, done: make(chan struct{}), createdAt: time.Now(), sequence: serverReqSequence}
	serverReqMu.Unlock()
	return ch
}

// ParkClarifyBatch registers an open batch-clarify request for clarify.lock.
func ParkClarifyBatch(id string, qids []string) {
	serverReqMu.Lock()
	serverReqSequence++
	serverReqs[id] = &pendingServerRequest{
		id: id, resultChannel: make(chan map[string]any, 1), done: make(chan struct{}),
		qids: append([]string(nil), qids...), locked: map[string]any{},
		createdAt: time.Now(), sequence: serverReqSequence,
	}
	serverReqMu.Unlock()
}

// LockAnswer locks one batch answer. A nil return means the request expired.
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
		remaining = []string{}
		req.result = map[string]any{"answers": copyAnswers(req.locked), "outcome": "submitted"}
		req.answered, req.settled = true, true
		delete(serverReqs, requestID)
		close(req.done)
	}
	serverReqMu.Unlock()
	return remaining, nil
}

func copyAnswers(locked map[string]any) map[string]any {
	out := make(map[string]any, len(locked))
	for k, v := range locked {
		out[k] = v
	}
	return out
}

// ResolveResponse is the session-scoped request.answer compatibility path.
func ResolveResponse(id string, result map[string]any) bool {
	return ResolveResponseFrame(id, result, nil, nil)
}

// ResolveResponseFrame routes a client response frame. The first settlement
// wins, including a response that races a timeout or cancellation.
func ResolveResponseFrame(id string, result map[string]any, rpcErr *rpcError, from *transport) bool {
	serverReqMu.Lock()
	req := serverReqs[id]
	if req == nil {
		serverReqMu.Unlock()
		return false
	}
	if req.owner != nil && req.owner != from {
		serverReqMu.Unlock()
		return false
	}
	var clients []*transport
	// A relayed decline without a source transport cannot vote for any
	// attached window. Keep the request open until the attached windows answer.
	if rpcErr != nil && rpcErr.Code == NotShownCode && from == nil && req.owner == nil {
		serverReqMu.Unlock()
		return true
	}
	if rpcErr != nil && rpcErr.Code == NotShownCode && req.owner == nil {
		declineSID := req.sid
		serverReqMu.Unlock()
		clients = requestClients(declineSID)
		serverReqMu.Lock()
		req = serverReqs[id]
		if req == nil {
			serverReqMu.Unlock()
			return true
		}
		if req.owner != nil {
			serverReqMu.Unlock()
			return false
		}
		if req.declined == nil {
			req.declined = map[*transport]struct{}{}
		}
		req.declined[from] = struct{}{}
		allDeclined := len(clients) > 0
		for _, client := range clients {
			if _, ok := req.declined[client]; !ok {
				allDeclined = false
				break
			}
		}
		if !allDeclined {
			serverReqMu.Unlock()
			return true
		}
		encoded := gatewayJSON(map[string]any{"success": false, "error": NotShownMessage})
		result = map[string]any{"value": encoded}
		rpcErr = nil
	}
	delete(serverReqs, id)
	if rpcErr != nil {
		req.result, req.answered = nil, false
	} else {
		if result == nil {
			result = map[string]any{}
		}
		if len(req.qids) > 0 {
			if answers, ok := result["answers"].(map[string]any); ok {
				merged := copyAnswers(req.locked)
				for key, value := range answers {
					merged[key] = value
				}
				result["answers"] = merged
			} else {
				result["answers"] = copyAnswers(req.locked)
			}
			if _, ok := result["outcome"]; !ok {
				result["outcome"] = "submitted"
			}
		}
		req.result, req.answered = result, true
	}
	req.settled = true
	resultChannel := req.resultChannel
	close(req.done)
	serverReqMu.Unlock()
	if resultChannel != nil {
		select {
		case resultChannel <- req.result:
		default:
		}
	}
	return true
}

// requestClients returns the advertised transports attached to a live session.
func requestClients(sid string) []*transport {
	liveMu.Lock()
	session := liveByRuntime[sid]
	var clients []*transport
	if session != nil {
		for client := range session.transports {
			clients = append(clients, client)
		}
	}
	liveMu.Unlock()
	serverReqMu.Lock()
	defer serverReqMu.Unlock()
	out := clients[:0]
	for _, client := range clients {
		if client.serverRequests {
			out = append(out, client)
		}
	}
	return out
}

// sendServerRequest sends one real JSON-RPC request and waits for its response.
func (t *transport) sendServerRequest(ctx context.Context, method, sid string, params map[string]any, timeout time.Duration) (map[string]any, bool) {
	return t.sendServerRequestHook(ctx, method, sid, params, timeout, nil)
}

// sendServerRequestHook lets a queue-backed caller attach its settlement hook
// before the first frame is written, closing the resolve-before-send race.
func (t *transport) sendServerRequestHook(ctx context.Context, method, sid string, params map[string]any, timeout time.Duration, registered func(string) bool) (map[string]any, bool) {
	if t == nil {
		return nil, false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	liveMu.Lock()
	session := liveByRuntime[sid]
	var clients []*transport
	if session != nil {
		for client := range session.transports {
			clients = append(clients, client)
		}
	}
	liveMu.Unlock()
	if problem := serverRequestProblem(method, params); problem != "" {
		return nil, false
	}
	var random [6]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, false
	}
	req := &pendingServerRequest{
		id: "srq-" + hex.EncodeToString(random[:]), sid: sid, method: method,
		params: copyParams(params), replayable: canReplayServerRequest(method, params),
		createdAt: time.Now(), done: make(chan struct{}), owner: t, targets: clients,
		declined: map[*transport]struct{}{},
	}
	if sid != "" {
		// Session requests are shared by the windows attached to that session.
		// Only session-less requests are pinned to the socket that asked.
		req.owner = nil
	}
	serverReqMu.Lock()
	answerable := t.serverRequests
	if sid != "" {
		answerable = false
		for _, client := range clients {
			if client.serverRequests {
				answerable = true
				break
			}
		}
	}
	if !answerable {
		serverReqMu.Unlock()
		return nil, false
	}
	serverReqSequence++
	req.sequence = serverReqSequence
	frame := req.frame()
	if !req.replayable {
		req.params = map[string]any{}
	}
	targets := []*transport{t}
	if req.owner == nil {
		targets = nil
		for _, client := range clients {
			if client.serverRequests {
				targets = append(targets, client)
			}
		}
	}
	req.targets = targets
	req.writing = true
	serverReqs[req.id] = req
	serverReqMu.Unlock()
	if registered != nil && !registered(req.id) {
		serverReqMu.Lock()
		if serverReqs[req.id] == req {
			delete(serverReqs, req.id)
			req.settled = true
			close(req.done)
		}
		serverReqMu.Unlock()
		return nil, false
	}
	writeFailed := 0
	for _, client := range targets {
		if client.peer.send(frame) != nil {
			writeFailed++
		}
	}
	serverReqMu.Lock()
	req.writing = false
	withdrawn := req.withdrawn
	serverReqMu.Unlock()
	if writeFailed == len(targets) {
		serverReqMu.Lock()
		if serverReqs[req.id] == req {
			delete(serverReqs, req.id)
			req.settled = true
			close(req.done)
		}
		serverReqMu.Unlock()
		return nil, false
	}
	if withdrawn != "" {
		req.emitServerCancel(withdrawn)
	}
	var timer *time.Timer
	var timeoutCh <-chan time.Time
	if timeout == 0 {
		immediate := make(chan time.Time, 1)
		immediate <- time.Now()
		timeoutCh = immediate
	} else if timeout > 0 {
		timer = time.NewTimer(timeout)
		defer timer.Stop()
		timeoutCh = timer.C
	}
	select {
	case <-req.done:
	case <-ctx.Done():
		cancelServerRequest(req, "interrupted")
	case <-timeoutCh:
	}
	serverReqMu.Lock()
	timedOut := serverReqs[req.id] == req
	if timedOut {
		delete(serverReqs, req.id)
		req.settled = true
		close(req.done)
	}
	answered, result := req.answered, req.result
	locked := copyAnswers(req.locked)
	batch := len(req.qids) > 0
	serverReqMu.Unlock()
	if answered {
		if result == nil {
			result = map[string]any{}
		}
		return result, true
	}
	if timedOut {
		req.emitServerCancel("timeout")
		if batch {
			return map[string]any{"answers": locked, "outcome": "timed_out"}, true
		}
	}
	return nil, false
}

func cancelServerRequestID(id, reason string) bool {
	serverReqMu.Lock()
	req := serverReqs[id]
	serverReqMu.Unlock()
	return req != nil && cancelServerRequest(req, reason)
}

func copyParams(params map[string]any) map[string]any {
	out := make(map[string]any, len(params))
	for key, value := range params {
		out[key] = value
	}
	return out
}

func canReplayServerRequest(method string, params map[string]any) bool {
	action, _ := params["action"].(string)
	return !(method == "preview.act" && action == "vault")
}

func (r *pendingServerRequest) emitServerCancel(reason string) {
	for _, target := range r.targets {
		if target.peer != nil {
			_ = target.peer.send(map[string]any{"jsonrpc": "2.0", "method": "event", "params": map[string]any{
				"session_id": r.sid, "type": "request.cancel",
				"payload": map[string]any{"id": r.id, "method": r.method, "reason": reason},
			}})
		}
	}
}

func cancelServerRequest(req *pendingServerRequest, reason string) bool {
	serverReqMu.Lock()
	if serverReqs[req.id] != req {
		serverReqMu.Unlock()
		return false
	}
	delete(serverReqs, req.id)
	req.settled = true
	if len(req.qids) > 0 {
		req.result = map[string]any{"answers": copyAnswers(req.locked), "outcome": "cancelled"}
		req.answered = true
	}
	writing := req.writing
	if writing {
		req.withdrawn = reason
	}
	result := req.result
	resultChannel := req.resultChannel
	close(req.done)
	serverReqMu.Unlock()
	if result != nil {
		select {
		case resultChannel <- result:
		default:
		}
	}
	if !writing {
		if reason != "shutdown" {
			req.emitServerCancel(reason)
		}
	}
	return true
}

// CancelServerRequests withdraws matching open requests and returns the count.
func CancelServerRequests(sid, method, reason string) int {
	serverReqMu.Lock()
	var targets []*pendingServerRequest
	for _, req := range serverReqs {
		if (sid == "" || req.sid == sid) && (method == "" || req.method == method) {
			targets = append(targets, req)
		}
	}
	serverReqMu.Unlock()
	for _, req := range targets {
		cancelServerRequest(req, reason)
	}
	return len(targets)
}

func forgetServerTransport(t *transport) {
	if t == nil {
		return
	}
	serverReqMu.Lock()
	t.serverRequests = false
	var targets []*pendingServerRequest
	for _, req := range serverReqs {
		if req.owner == t {
			targets = append(targets, req)
		}
	}
	serverReqMu.Unlock()
	for _, req := range targets {
		cancelServerRequest(req, "shutdown")
	}
}

// OpenServerRequests returns replayable unanswered requests, oldest first.
func OpenServerRequests(sid string) []map[string]any {
	serverReqMu.Lock()
	var reqs []*pendingServerRequest
	for _, req := range serverReqs {
		if req.sid == sid && req.replayable {
			reqs = append(reqs, req)
		}
	}
	sort.Slice(reqs, func(i, j int) bool { return reqs[i].sequence < reqs[j].sequence })
	out := make([]map[string]any, 0, len(reqs))
	for _, req := range reqs {
		out = append(out, req.snapshot())
	}
	serverReqMu.Unlock()
	return out
}

// PendingServerRequestKind returns the oldest request method for a session.
func PendingServerRequestKind(sid string) string {
	serverReqMu.Lock()
	defer serverReqMu.Unlock()
	var oldest *pendingServerRequest
	for _, req := range serverReqs {
		if req.sid == sid && (oldest == nil || req.sequence < oldest.sequence) {
			oldest = req
		}
	}
	if oldest == nil {
		return ""
	}
	return oldest.method
}

// ResetServerRequests clears pending state for tests.
func ResetServerRequests() {
	serverReqMu.Lock()
	serverReqs = map[string]*pendingServerRequest{}
	serverReqMu.Unlock()
}

// RelayComputeHostResponse remains false until the hosted-room relay lands.
func RelayComputeHostResponse(id string, result map[string]any) bool { return false }

var serverRequestFields = map[string][]string{
	"clarify":             {"questions", "answers", "owner"},
	"approval":            {"request_id", "command", "description", "choices", "pattern_key", "pattern_keys", "allow_permanent", "allow_session", "smart_denied", "tool_name", "gateway_session_id", "kind", "path", "access", "host", "label", "risk", "surface"},
	"sudo":                {"command"},
	"secret":              {"env_var", "prompt", "metadata"},
	"vault.unlock_prompt": {"backend", "display_name"},
	"vault.save_login":    {"origin", "site"},
	"vault.code":          {"site", "hint"},
	"terminal.read":       {"start", "count"},
	"preview.read":        {"start", "count"},
	"window.read":         {},
	"preview.act":         {"action", "ref", "selector", "text", "key", "submit", "full", "to", "amount", "max", "allow_shortcut", "vault"},
	"tour":                {"action", "surface", "selector", "title", "text", "side", "steps", "step_index", "preset"},
	"theme.apply":         {"accent", "mode", "layout"},
	"theme.pick":          {"picker"},
	"setup_beat":          {"beat", "question", "tool_call_id", "card"},
}

func serverRequestProblem(method string, params map[string]any) string {
	allowed, ok := serverRequestFields[method]
	if !ok {
		return "unknown server request method"
	}
	for key := range params {
		found := false
		for _, candidate := range allowed {
			if key == candidate {
				found = true
				break
			}
		}
		if !found {
			return "unknown parameter " + key
		}
	}
	return ""
}
