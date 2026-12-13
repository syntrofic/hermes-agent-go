package tuigateway

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

type requestCapture struct {
	mu     sync.Mutex
	frames []map[string]any
}

func (c *requestCapture) write(value any) error {
	if raw, ok := value.(json.RawMessage); ok {
		var decoded any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return err
		}
		value = decoded
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.frames = append(c.frames, value.(map[string]any))
	return nil
}

func (c *requestCapture) snapshot() []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]map[string]any(nil), c.frames...)
}

func (c *requestCapture) waitFrame(t *testing.T, method string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, frame := range c.snapshot() {
			if frame["method"] == method {
				return frame
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("frame %s not received: %#v", method, c.snapshot())
	return nil
}

func newRequestConn(t *testing.T) (Conn, *requestCapture, func()) {
	t.Helper()
	ResetServerRequests()
	resetLiveSessions()
	t.Cleanup(func() {
		ResetServerRequests()
		resetLiveSessions()
	})
	capture := &requestCapture{}
	conn := Conn{Epoch: "0123456789abcdef0123456789abcdef"}
	stop := conn.bindTransport(context.Background(), capture.write)
	return conn, capture, stop
}

func liveSessionForTransport(t *testing.T, conn Conn) *liveSession {
	t.Helper()
	response := conn.HandleLine(`{"jsonrpc":"2.0","id":1,"method":"session.create","params":{"source":"desktop"}}`)
	rpc, ok := response.(rpcResponse)
	if !ok {
		t.Fatalf("create response: %#v", response)
	}
	result := rpc.Result.(map[string]any)
	return liveByRuntime[result["session_id"].(string)]
}

func TestServerRequestRoundTripThroughConn(t *testing.T) {
	conn, capture, stop := newRequestConn(t)
	defer stop()
	session := liveSessionForTransport(t, conn)
	conn.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}`)
	type answer struct {
		result map[string]any
		ok     bool
	}
	done := make(chan answer, 1)
	go func() {
		result, ok := conn.transport.sendServerRequest(context.Background(), "preview.read", session.RuntimeID, map[string]any{"start": 0, "count": 20}, time.Second)
		done <- answer{result: result, ok: ok}
	}()
	frame := capture.waitFrame(t, "preview.read")
	id, ok := frame["id"].(string)
	if !ok || !strings.HasPrefix(id, "srq-") || len(id) != 16 {
		t.Fatalf("request id: %#v", frame["id"])
	}
	params := frame["params"].(map[string]any)
	if params["session_id"] != session.RuntimeID || params["start"] != 0 || params["count"] != 20 {
		t.Fatalf("request params: %#v", params)
	}
	if response := conn.HandleLine(fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":{"value":"page text"}}`, id)); response != nil {
		t.Fatalf("response frame replied to: %#v", response)
	}
	select {
	case got := <-done:
		if !got.ok || got.result["value"] != "page text" {
			t.Fatalf("answer: %#v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("request did not resolve")
	}
	if open := OpenServerRequests(session.RuntimeID); len(open) != 0 {
		t.Fatalf("open requests: %#v", open)
	}
}

func TestServerRequestTimeoutEmitsOneCancel(t *testing.T) {
	conn, capture, stop := newRequestConn(t)
	defer stop()
	session := liveSessionForTransport(t, conn)
	conn.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}`)
	result, ok := conn.transport.sendServerRequest(context.Background(), "tour", session.RuntimeID, map[string]any{"action": "targets"}, 0)
	if ok || result != nil {
		t.Fatalf("timeout result: %#v %v", result, ok)
	}
	frames := capture.snapshot()
	if len(frames) != 2 {
		t.Fatalf("frames: %#v", frames)
	}
	cancel, ok := frames[1]["params"].(map[string]any)
	if !ok || cancel["type"] != "request.cancel" || cancel["session_id"] != session.RuntimeID {
		t.Fatalf("cancel event: %#v", frames[1])
	}
	payload := cancel["payload"].(map[string]any)
	if payload["id"] != frames[0]["id"] || payload["reason"] != "timeout" {
		t.Fatalf("cancel payload: %#v", payload)
	}
	if ResolveResponse(frames[0]["id"].(string), map[string]any{"value": "late"}) {
		t.Fatal("late response was not dropped")
	}
}

func TestServerRequestContextCancellationIsScoped(t *testing.T) {
	conn, capture, stop := newRequestConn(t)
	defer stop()
	first := liveSessionForTransport(t, conn)
	response := conn.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"session.create","params":{"source":"desktop"}}`)
	second := liveByRuntime[response.(rpcResponse).Result.(map[string]any)["session_id"].(string)]
	conn.HandleLine(`{"jsonrpc":"2.0","id":3,"method":"client.capabilities","params":{"server_requests":true}}`)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() {
		_, ok := conn.transport.sendServerRequest(ctx, "preview.read", first.RuntimeID, map[string]any{}, time.Hour)
		done <- ok
	}()
	firstFrame := capture.waitFrame(t, "preview.read")
	go func() {
		_, _ = conn.transport.sendServerRequest(context.Background(), "preview.read", second.RuntimeID, map[string]any{}, time.Hour)
	}()
	capture.waitFrameCount(t, "preview.read", 2)
	if count := CancelServerRequests(first.RuntimeID, "", "interrupted"); count != 1 {
		t.Fatalf("cancelled %d", count)
	}
	cancel()
	select {
	case ok := <-done:
		if ok {
			t.Fatal("cancelled request returned an answer")
		}
	case <-time.After(time.Second):
		t.Fatal("cancel did not release waiter")
	}
	if open := OpenServerRequests(second.RuntimeID); len(open) != 1 {
		t.Fatalf("other session touched: %#v", open)
	}
	CancelServerRequests(second.RuntimeID, "", "session_closed")
	if firstFrame["method"] != "preview.read" {
		t.Fatal("first frame changed")
	}
}

func (c *requestCapture) waitFrameCount(t *testing.T, method string, count int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		seen := 0
		for _, frame := range c.snapshot() {
			if frame["method"] == method {
				seen++
			}
		}
		if seen >= count {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("frames %s count %d not received: %#v", method, count, c.snapshot())
}

func TestServerRequestErrorAndCapabilityFailFast(t *testing.T) {
	conn, capture, stop := newRequestConn(t)
	defer stop()
	session := liveSessionForTransport(t, conn)
	start := time.Now()
	if result, ok := conn.transport.sendServerRequest(context.Background(), "preview.read", session.RuntimeID, map[string]any{}, time.Second); ok || result != nil {
		t.Fatalf("unadvertised result: %#v %v", result, ok)
	}
	if time.Since(start) > 100*time.Millisecond || len(capture.snapshot()) != 0 {
		t.Fatalf("unadvertised request was sent: %#v", capture.snapshot())
	}
	conn.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}`)
	done := make(chan bool, 1)
	go func() {
		_, ok := conn.transport.sendServerRequest(context.Background(), "preview.read", session.RuntimeID, map[string]any{}, time.Second)
		done <- ok
	}()
	frame := capture.waitFrame(t, "preview.read")
	if !ResolveResponseFrame(frame["id"].(string), nil, &rpcError{Code: -32601, Message: "method not found"}, conn.transport) {
		t.Fatal("error response was not routed")
	}
	select {
	case ok := <-done:
		if ok {
			t.Fatal("error response returned success")
		}
	case <-time.After(time.Second):
		t.Fatal("error response did not settle")
	}
}

func TestServerRequestNotShownVotesAndOwnerAnswer(t *testing.T) {
	conn, capture, stop := newRequestConn(t)
	defer stop()
	session := liveSessionForTransport(t, conn)
	otherCapture := &requestCapture{}
	other := Conn{Epoch: "other"}
	other.bindTransport(context.Background(), otherCapture.write)
	attachSessionTransport(session, other.transport)
	conn.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}`)
	other.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}`)
	done := make(chan map[string]any, 1)
	go func() {
		result, _ := conn.transport.sendServerRequest(context.Background(), "preview.read", session.RuntimeID, map[string]any{}, time.Second)
		done <- result
	}()
	frame := capture.waitFrame(t, "preview.read")
	if !ResolveResponseFrame(frame["id"].(string), nil, &rpcError{Code: NotShownCode}, conn.transport) {
		t.Fatal("first decline rejected")
	}
	select {
	case result := <-done:
		t.Fatalf("bystander beat owner: %#v", result)
	default:
	}
	if len(OpenServerRequests(session.RuntimeID)) != 1 {
		t.Fatal("request closed before owner answered")
	}
	if !ResolveResponseFrame(frame["id"].(string), map[string]any{"value": "owner page"}, nil, other.transport) {
		t.Fatal("owner answer rejected")
	}
	if result := <-done; result["value"] != "owner page" {
		t.Fatalf("owner result: %#v", result)
	}
}

func TestServerRequestDeclineRechecksAttachedWindows(t *testing.T) {
	conn, first, stop := newRequestConn(t)
	defer stop()
	session := liveSessionForTransport(t, conn)
	second := &requestCapture{}
	initialOther := Conn{Epoch: "initial-other"}
	stopInitialOther := initialOther.bindTransport(context.Background(), second.write)
	defer stopInitialOther()
	attachSessionTransport(session, initialOther.transport)
	conn.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}`)
	initialOther.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}`)
	done := make(chan map[string]any, 1)
	go func() {
		result, _ := conn.transport.sendServerRequest(context.Background(), "preview.read", session.RuntimeID, map[string]any{}, time.Second)
		done <- result
	}()
	frame := first.waitFrame(t, "preview.read")
	secondFrame := second.waitFrame(t, "preview.read")
	if !ResolveResponseFrame(frame["id"].(string), nil, &rpcError{Code: NotShownCode}, conn.transport) {
		t.Fatal("first window decline rejected")
	}
	lateCapture := &requestCapture{}
	other := Conn{Epoch: "late"}
	stopOther := other.bindTransport(context.Background(), lateCapture.write)
	defer stopOther()
	attachSessionTransport(session, other.transport)
	other.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}`)
	if !ResolveResponseFrame(frame["id"].(string), nil, &rpcError{Code: NotShownCode}, initialOther.transport) {
		t.Fatal("second initial window decline rejected")
	}
	select {
	case result := <-done:
		t.Fatalf("request settled before the late window answered: %#v", result)
	default:
	}
	if secondFrame["id"] != frame["id"] {
		t.Fatal("initial windows received different requests")
	}
	if !ResolveResponseFrame(frame["id"].(string), nil, &rpcError{Code: NotShownCode}, other.transport) {
		t.Fatal("late window final decline rejected")
	}
	select {
	case result := <-done:
		if result == nil {
			t.Fatal("all current windows declined without a result")
		}
	case <-time.After(time.Second):
		t.Fatal("all current windows declined without settling")
	}
}

func TestServerRequestFanoutAndAllWindowsDecline(t *testing.T) {
	conn, first, stop := newRequestConn(t)
	defer stop()
	session := liveSessionForTransport(t, conn)
	second := &requestCapture{}
	other := Conn{Epoch: "other"}
	other.bindTransport(context.Background(), second.write)
	attachSessionTransport(session, other.transport)
	conn.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}`)
	other.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}`)
	done := make(chan map[string]any, 1)
	go func() {
		result, _ := conn.transport.sendServerRequest(context.Background(), "preview.read", session.RuntimeID, map[string]any{}, time.Second)
		done <- result
	}()
	firstFrame := first.waitFrame(t, "preview.read")
	secondFrame := second.waitFrame(t, "preview.read")
	if firstFrame["id"] != secondFrame["id"] {
		t.Fatalf("windows received different requests: %#v %#v", firstFrame, secondFrame)
	}
	id := firstFrame["id"].(string)
	if !ResolveResponseFrame(id, nil, &rpcError{Code: NotShownCode}, nil) {
		t.Fatal("unattributed decline was rejected")
	}
	if len(OpenServerRequests(session.RuntimeID)) != 1 {
		t.Fatal("unattributed decline settled the request")
	}
	if !ResolveResponseFrame(id, nil, &rpcError{Code: NotShownCode}, conn.transport) {
		t.Fatal("first window decline was rejected")
	}
	select {
	case result := <-done:
		t.Fatalf("request closed before every window declined: %#v", result)
	default:
	}
	ResolveResponseFrame(id, nil, &rpcError{Code: NotShownCode}, other.transport)
	select {
	case result := <-done:
		var decoded map[string]any
		if err := json.Unmarshal([]byte(result["value"].(string)), &decoded); err != nil || decoded["error"] != NotShownMessage {
			t.Fatalf("not-shown result: %#v", result)
		}
	case <-time.After(time.Second):
		t.Fatal("all-window decline did not settle")
	}
}

func TestServerRequestFanoutCancelAndReplay(t *testing.T) {
	conn, first, stop := newRequestConn(t)
	defer stop()
	session := liveSessionForTransport(t, conn)
	second := &requestCapture{}
	other := Conn{Epoch: "other"}
	other.bindTransport(context.Background(), second.write)
	attachSessionTransport(session, other.transport)
	conn.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}`)
	other.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}`)
	done := make(chan bool, 1)
	go func() {
		_, ok := conn.transport.sendServerRequest(context.Background(), "tour", session.RuntimeID, map[string]any{"action": "targets"}, time.Hour)
		done <- ok
	}()
	frame := first.waitFrame(t, "tour")
	secondFrame := second.waitFrame(t, "tour")
	if frame["id"] != secondFrame["id"] {
		t.Fatal("request did not fan out")
	}
	response := conn.HandleLine(`{"jsonrpc":"2.0","id":100,"method":"session.resume","params":{"session_id":"` + session.RuntimeID + `"}}`)
	if open := response.(rpcResponse).Result.(map[string]any)["open_requests"].([]map[string]any); len(open) != 1 {
		t.Fatalf("resume replay: %#v", open)
	}
	if CancelServerRequests(session.RuntimeID, "", "interrupted") != 1 {
		t.Fatal("cancel count")
	}
	if <-done {
		t.Fatal("cancelled request returned success")
	}
	for _, capture := range []*requestCapture{first, second} {
		cancel := capture.waitFrame(t, "event")
		params := cancel["params"].(map[string]any)
		if params["type"] != "request.cancel" || params["payload"].(map[string]any)["reason"] != "interrupted" {
			t.Fatalf("cancel fanout: %#v", cancel)
		}
	}
}

func TestServerRequestDisconnectCancelsBridgeWait(t *testing.T) {
	conn, capture, stop := newRequestConn(t)
	defer stop()
	session := liveSessionForTransport(t, conn)
	conn.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}`)
	bridge := newDesktopBridge(conn, session)
	done := make(chan string, 1)
	go func() { done <- bridge.ReadTerminal(nil, nil) }()
	capture.waitFrame(t, "terminal.read")
	stop()
	select {
	case result := <-done:
		if !strings.Contains(result, "No in-app terminal answered") {
			t.Fatalf("disconnect result: %s", result)
		}
	case <-time.After(time.Second):
		t.Fatal("disconnect did not cancel bridge wait")
	}
}

func TestDesktopPreviewEventsAndRead(t *testing.T) {
	conn, capture, stop := newRequestConn(t)
	defer stop()
	session := liveSessionForTransport(t, conn)
	conn.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}`)
	bridge := newDesktopBridge(conn, session)
	result := bridge.DesktopPreview("open", map[string]any{"url": "www.example.com", "label": " Example "})
	var decoded map[string]any
	if err := json.Unmarshal([]byte(result), &decoded); err != nil || decoded["url"] != "https://www.example.com" {
		t.Fatalf("open result: %s", result)
	}
	event := capture.snapshot()[0]["params"].(map[string]any)
	if event["type"] != "preview.open" || event["session_id"] != session.RuntimeID || event["payload"].(map[string]any)["label"] != "Example" {
		t.Fatalf("open event: %#v", event)
	}
	done := make(chan string, 1)
	go func() { done <- bridge.DesktopPreview("read", map[string]any{"start": -5, "count": 0}) }()
	frame := capture.waitFrame(t, "preview.read")
	params := frame["params"].(map[string]any)
	if params["start"] != 0 || params["count"] != 1 {
		t.Fatalf("read floors: %#v", params)
	}
	ResolveResponseFrame(frame["id"].(string), map[string]any{"value": `{"kind":"url","text":"hello"}`}, nil, conn.transport)
	if result := <-done; !strings.Contains(result, "hello") {
		t.Fatalf("read result: %s", result)
	}
}

func TestDesktopPreviewReadJSONAndDirectoryGuards(t *testing.T) {
	conn, capture, stop := newRequestConn(t)
	defer stop()
	session := liveSessionForTransport(t, conn)
	conn.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}`)
	bridge := newDesktopBridge(conn, session)
	dir := t.TempDir()
	if got := bridge.DesktopPreview("open", map[string]any{"url": "file://" + dir}); !strings.Contains(got, "directories are not previewable") {
		t.Fatalf("directory guard: %s", got)
	}
	if got := bridge.DesktopPreview("open", map[string]any{"url": "  "}); !strings.Contains(got, "url is required") {
		t.Fatalf("missing target: %s", got)
	}
	if len(capture.snapshot()) != 0 {
		t.Fatalf("invalid open emitted events: %#v", capture.snapshot())
	}
	redact.RegisterProfileVaultValue(session.ProfileHome, "hunter2")
	t.Cleanup(func() { redact.ClearProfileVaultValues(session.ProfileHome) })
	done := make(chan string, 1)
	go func() { done <- bridge.ReadTerminal(nil, nil) }()
	frame := capture.waitFrame(t, "terminal.read")
	ResolveResponseFrame(frame["id"].(string), map[string]any{"value": "terminal text"}, nil, conn.transport)
	if got := <-done; got != `{"text": "terminal text"}` {
		t.Fatalf("terminal passthrough: %s", got)
	}
	go func() { done <- bridge.DesktopPreview("read", nil) }()
	frame = capture.waitFrame(t, "preview.read")
	ResolveResponseFrame(frame["id"].(string), map[string]any{"value": `{"text":"hunter2 <ok>","nested":{"n":1}}`}, nil, conn.transport)
	if got := <-done; strings.Contains(got, "hunter2") || !strings.Contains(got, "<ok>") || !strings.Contains(got, `"nested": {"n": 1}`) {
		t.Fatalf("preview redaction/format: %s", got)
	}
}

func TestDesktopBridgeProbeLadders(t *testing.T) {
	ResetServerRequests()
	resetLiveSessions()
	t.Cleanup(func() {
		ResetServerRequests()
		resetLiveSessions()
	})
	conn, capture, stop := newRequestConn(t)
	defer stop()
	session := liveSessionForTransport(t, conn)
	conn.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}`)
	bridge := newDesktopBridge(conn, session)
	if tourProbe != 10*time.Second || previewProbe != 10*time.Second || previewRetry != 30*time.Second || tourTimeout != 45*time.Second || previewAct != 45*time.Second {
		t.Fatal("probe constants changed")
	}
	done := make(chan string, 1)
	go func() { done <- bridge.GUITour(map[string]any{"action": "targets"}) }()
	frame := capture.waitFrame(t, "tour")
	ResolveResponseFrame(frame["id"].(string), map[string]any{"value": `{"success":true}`}, nil, conn.transport)
	if result := <-done; !strings.Contains(result, "success") {
		t.Fatalf("tour result: %s", result)
	}
	liveMu.Lock()
	session.tourBridge = "unanswered"
	liveMu.Unlock()
	before := len(capture.snapshot())
	if result := bridge.GUITour(map[string]any{"action": "targets"}); !strings.Contains(result, "Do not retry") {
		t.Fatalf("tour unavailable: %s", result)
	}
	if len(capture.snapshot()) != before {
		t.Fatal("unanswered tour sent another request")
	}
	go func() { done <- bridge.DrivePreview(map[string]any{"action": "elements"}) }()
	frame = capture.waitFrame(t, "preview.act")
	ResolveResponseFrame(frame["id"].(string), map[string]any{"value": `{"success":true}`}, nil, conn.transport)
	<-done
	liveMu.Lock()
	session.previewBridge = "unanswered"
	session.previewRetryAt = time.Now().Add(time.Hour)
	liveMu.Unlock()
	before = len(capture.snapshot())
	if result := bridge.DrivePreview(map[string]any{"action": "scroll"}); !strings.Contains(result, "short cooldown") {
		t.Fatalf("preview cooldown: %s", result)
	}
	if len(capture.snapshot()) != before {
		t.Fatal("preview cooldown sent a request")
	}
}
