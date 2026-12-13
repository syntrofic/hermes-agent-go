package tuigateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/redact"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

func TestDeferredDesktopProjectDispatchThroughToolCall(t *testing.T) {
	env := tools.Env{Cwd: t.TempDir(), HermesHome: t.TempDir()}
	env.ValidNames = []string{"tool_search", "tool_describe", "tool_call"}
	env.Assembly = &tools.Assembly{Deferred: []string{"desktop_project"}}
	created := tools.Dispatch("tool_call", `{"name":"desktop_project","arguments":{"action":"create","name":"Deferred"}}`, env)
	var result map[string]any
	if err := json.Unmarshal([]byte(created), &result); err != nil || result["success"] != true {
		t.Fatalf("deferred project call failed: %s", created)
	}
	listed := tools.Dispatch("tool_call", `{"name":"desktop_project","arguments":{"action":"list"}}`, env)
	if !strings.Contains(listed, "Deferred") || !strings.Contains(listed, `"active_id"`) {
		t.Fatalf("deferred project list failed: %s", listed)
	}
}

func TestAuthorityDesktopToolCallReachesRenderer(t *testing.T) {
	profile := t.TempDir()
	t.Setenv("HOME", profile)
	t.Setenv("HERMES_HOME", profile)
	t.Setenv("HERMES_TUI_TOOLSETS", "")
	var requests int
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "text/event-stream")
		if requests == 1 {
			io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"preview-1\",\"type\":\"function\",\"function\":{\"name\":\"tool_call\",\"arguments\":\"{\\\"name\\\":\\\"desktop_preview\\\",\\\"arguments\\\":{\\\"action\\\":\\\"open\\\",\\\"url\\\":\\\"example.com\\\"}}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"opened\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer model.Close()
	a, err := NewAuthority(context.Background(), profile, "desktop-test")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	capture := &requestCapture{}
	conn := Conn{Authority: a, Epoch: "desktop-test"}
	stop := conn.bindTransport(context.Background(), capture.write)
	defer stop()
	conn.HandleLine(`{"jsonrpc":"2.0","id":1,"method":"client.capabilities","params":{"server_requests":true}}`)
	sid := ownerRPC(t, conn, "session.create", ownerParams{
		"request_id": "desktop-create", "source": "gui", "model": "mock-model",
		"provider": "custom", "api_key": "TESTONLY", "base_url": model.URL,
	}, "")["session_id"].(string)
	receipt := ownerRPC(t, conn, "prompt.submit", ownerParams{
		"session_id": sid, "input_id": "desktop-open", "text": "open example.com",
	}, "")["admission_id"].(string)
	var frame map[string]any
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, candidate := range capture.snapshot() {
			params, _ := candidate["params"].(map[string]any)
			if params["type"] == "preview.open" {
				frame = candidate
				break
			}
		}
		if frame != nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if frame == nil {
		t.Fatalf("preview.open event not received: %#v", capture.snapshot())
	}
	params := frame["params"].(map[string]any)
	if params["session_id"] != sid || params["type"] != "preview.open" || params["payload"].(map[string]any)["url"] != "https://example.com" {
		t.Fatalf("preview event: %#v", frame)
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		got := ownerRPC(t, conn, "prompt.receipt", ownerParams{"session_id": sid, "admission_id": receipt}, "")
		if got["status"] == "terminal" {
			if got["outcome"] != "completed" || requests != 2 {
				t.Fatalf("desktop turn: %#v requests=%d", got, requests)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("desktop turn did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDesktopToolDispatchThroughRealBridge(t *testing.T) {
	conn, capture, stop := newRequestConn(t)
	defer stop()
	session := liveSessionForTransport(t, conn)
	conn.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}`)
	env := tools.Env{Desktop: newDesktopBridge(conn, session), HermesHome: session.ProfileHome}
	type result struct {
		value string
	}
	done := make(chan result, 1)
	go func() { done <- result{tools.DrivePreview(map[string]any{"action": "elements", "max": 2.8}, env)} }()
	frame := capture.waitFrame(t, "preview.act")
	params := frame["params"].(map[string]any)
	if params["action"] != "elements" || params["max"] != 2 {
		t.Fatalf("wire payload: %#v", params)
	}
	ResolveResponseFrame(frame["id"].(string), map[string]any{"value": `{"items":[{"ref":"btn-ok"}]}`}, nil, conn.transport)
	if got := <-done; got.value != `{"items": [{"ref": "btn-ok"}]}` {
		t.Fatalf("drive result: %s", got.value)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && session.previewReprobe {
		time.Sleep(time.Millisecond)
	}
	redact.RegisterProfileVaultValue(session.ProfileHome, "hunter2")
	t.Cleanup(func() { redact.ClearProfileVaultValues(session.ProfileHome) })
	go func() {
		done <- result{tools.AnnotatePreview(map[string]any{"action": "add", "ref": "btn-ok", "label": "hunter2"}, env)}
	}()
	deadline = time.Now().Add(2 * time.Second)
	var annotateFrame map[string]any
	for time.Now().Before(deadline) {
		for _, candidate := range capture.snapshot() {
			if candidate["method"] == "preview.act" && candidate["id"] != frame["id"] {
				annotateFrame = candidate
				break
			}
		}
		if annotateFrame != nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if annotateFrame == nil {
		t.Fatal("annotate request not received")
	}
	ResolveResponseFrame(annotateFrame["id"].(string), map[string]any{"value": `{"text":"hunter2","success":true}`}, nil, conn.transport)
	if got := <-done; got.value != `{"text": "hunter2", "success": true}` {
		t.Fatalf("annotate must not redact: %s", got.value)
	}
	go func() { done <- result{tools.DesktopPreview(map[string]any{"action": "read"}, env)} }()
	frame = capture.waitFrame(t, "preview.read")
	ResolveResponseFrame(frame["id"].(string), map[string]any{"value": `{"text":"hunter2","success":true}`}, nil, conn.transport)
	if got := <-done; strings.Contains(got.value, "hunter2") {
		t.Fatalf("preview read leaked vault value: %s", got.value)
	}
}
