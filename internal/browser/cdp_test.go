package browser

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func mockCDP(t *testing.T, handle func(*websocket.Conn, map[string]any)) (endpoint, discovery string) {
	t.Helper()
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	mux.HandleFunc("/json/version", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"webSocketDebuggerUrl": "ws" + strings.TrimPrefix(server.URL, "http") + "/devtools/browser/test-token"})
	})
	mux.HandleFunc("/devtools/browser/test-token", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			_, data, err := conn.Read(context.Background())
			if err != nil {
				return
			}
			var req map[string]any
			if json.Unmarshal(data, &req) != nil {
				return
			}
			if handle != nil {
				handle(conn, req)
			}
		}
	})
	return server.URL, "ws" + strings.TrimPrefix(server.URL, "http") + "/devtools/browser/test-token"
}

func TestResolveDiscoveryAndRedactURL(t *testing.T) {
	discovery, ws := mockCDP(t, nil)
	got, err := Resolve(context.Background(), discovery)
	if err != nil || got != ws {
		t.Fatalf("Resolve = %q, %v", got, err)
	}
	got, err = Resolve(context.Background(), ws)
	if err != nil || got != ws {
		t.Fatalf("concrete Resolve = %q, %v", got, err)
	}
	secret := "http://user:password@example.test/devtools/browser/" + strings.Repeat("a", 36) + "?token=secret"
	redacted := RedactURL(secret)
	for _, value := range []string{"password", "secret", strings.Repeat("a", 36)} {
		if strings.Contains(redacted, value) {
			t.Fatalf("RedactURL leaked %q: %s", value, redacted)
		}
	}
}

func TestCDPCommandsAndEvents(t *testing.T) {
	discovery, _ := mockCDP(t, func(conn *websocket.Conn, req map[string]any) {
		method, _ := req["method"].(string)
		var result any = map[string]any{}
		switch method {
		case "Target.getTargets":
			result = map[string]any{"targetInfos": []any{map[string]any{"targetId": "tab-1", "type": "page"}}}
		case "Target.attachToTarget":
			result = map[string]any{"sessionId": "session-1"}
		case "Runtime.evaluate":
			result = map[string]any{"result": map[string]any{"type": "string", "value": "ok"}}
		case "Runtime.bad":
			_ = conn.Write(context.Background(), websocket.MessageText, mustJSON(map[string]any{"id": req["id"], "error": map[string]any{"code": -32601, "message": "unknown method"}}))
			return
		}
		_ = conn.Write(context.Background(), websocket.MessageText, mustJSON(map[string]any{"id": req["id"], "result": result}))
	})
	ws, err := Resolve(context.Background(), discovery)
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan string, 1)
	conn, err := Dial(context.Background(), ws, Options{OnEvent: func(method string, params map[string]any, sessionID string) {
		if method == "Page.frameNavigated" {
			events <- sessionID
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	targets, err := conn.Targets(ctx)
	if err != nil || len(targets) != 1 || targets[0]["targetId"] != "tab-1" {
		t.Fatalf("Targets = %#v, %v", targets, err)
	}
	sid, err := conn.Attach(ctx, "tab-1")
	if err != nil || sid != "session-1" {
		t.Fatalf("Attach = %q, %v", sid, err)
	}
	got, err := conn.CallSessionTimeout(ctx, sid, "Runtime.evaluate", map[string]any{"expression": "1"}, time.Second)
	if err != nil || got["result"].(map[string]any)["value"] != "ok" {
		t.Fatalf("CallSessionTimeout = %#v, %v", got, err)
	}
	if _, err := conn.CallSession(ctx, sid, "Runtime.bad", nil); err == nil {
		t.Fatal("expected protocol error")
	} else {
		var cdpErr *CDPError
		if !errors.As(err, &cdpErr) || cdpErr.Code != -32601 {
			t.Fatalf("error = %#v", err)
		}
	}
	select {
	case got := <-events:
		t.Fatalf("unexpected event %q", got)
	default:
	}
}

func TestCDPEventHandlerCanCall(t *testing.T) {
	discovery, _ := mockCDP(t, func(conn *websocket.Conn, req map[string]any) {
		if req["method"] == "Runtime.evaluate" {
			_ = conn.Write(context.Background(), websocket.MessageText, mustJSON(map[string]any{"method": "Page.loadEventFired", "params": map[string]any{"timestamp": 1.0}, "sessionId": "s"}))
		}
		_ = conn.Write(context.Background(), websocket.MessageText, mustJSON(map[string]any{"id": req["id"], "result": map[string]any{}}))
	})
	ws, _ := Resolve(context.Background(), discovery)
	done := make(chan error, 1)
	var conn *Conn
	var err error
	conn, err = Dial(context.Background(), ws, Options{OnEvent: func(method string, params map[string]any, sessionID string) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_, err := conn.CallSession(ctx, sessionID, "Runtime.evaluate", map[string]any{})
		done <- err
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := conn.Call(ctx, "Runtime.evaluate", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("event handler deadlocked")
	}
}

func TestCallOnceTargetAndTimeout(t *testing.T) {
	discovery, _ := mockCDP(t, func(conn *websocket.Conn, req map[string]any) {
		if req["method"] == "Runtime.evaluate" {
			time.Sleep(150 * time.Millisecond)
		}
		_ = conn.Write(context.Background(), websocket.MessageText, mustJSON(map[string]any{"id": req["id"], "result": map[string]any{"sessionId": "s"}}))
	})
	ws, _ := Resolve(context.Background(), discovery)
	result, err := CallOnce(context.Background(), ws, "Runtime.evaluate", nil, "tab", Options{CallTimeout: 20 * time.Millisecond})
	if result != nil || err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("CallOnce = %#v, %v", result, err)
	}
}

func TestResolveRejectsSecretEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json/version" {
			t.Errorf("path %q", r.URL.Path)
		}
		io.WriteString(w, `{"webSocketDebuggerUrl":"ws://127.0.0.1/devtools/browser/`+strings.Repeat("z", 40)+`"}`)
	}))
	defer server.Close()
	u := strings.Replace(server.URL, "127.0.0.1", "127.0.0.1", 1) + "/devtools/browser/" + strings.Repeat("z", 40)
	_, err := Resolve(context.Background(), u)
	if err == nil {
		t.Fatal("expected request error")
	}
	if strings.Contains(err.Error(), "password") || strings.Contains(err.Error(), strings.Repeat("z", 10)) {
		t.Fatalf("error leaked endpoint credentials: %v", err)
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func TestCDPResponsesRouteByID(t *testing.T) {
	discovery, _ := mockCDP(t, func(conn *websocket.Conn, req map[string]any) {
		// The first response deliberately waits for the second request. A reader
		// that assumes sequential responses would time out the first call.
		_ = conn.Write(context.Background(), websocket.MessageText, mustJSON(map[string]any{"id": req["id"], "result": map[string]any{"value": "second"}}))
		if req["method"] == "Target.getTargets" {
			_ = conn.Write(context.Background(), websocket.MessageText, mustJSON(map[string]any{"id": req["id"], "result": map[string]any{"targetInfos": []any{}}}))
		}
	})
	ws, _ := Resolve(context.Background(), discovery)
	conn, err := Dial(context.Background(), ws, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var calls atomic.Int32
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, err := conn.Call(ctx, "Target.getTargets", nil)
		if err == nil {
			calls.Add(1)
		}
		done <- err
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := conn.Call(ctx, "Runtime.evaluate", nil); err != nil {
		t.Fatal(err)
	}
	<-done
	if calls.Load() != 1 {
		t.Fatalf("completed target calls = %d", calls.Load())
	}
}
