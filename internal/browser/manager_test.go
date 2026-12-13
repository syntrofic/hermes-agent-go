package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func supervisorFixture(t *testing.T) (string, string, *atomic.Int32) {
	t.Helper()
	var connections atomic.Int32
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	ws := "ws" + strings.TrimPrefix(server.URL, "http") + "/devtools/browser/manager-token"
	mux.HandleFunc("/json/version", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"webSocketDebuggerUrl": ws})
	})
	mux.HandleFunc("/devtools/browser/manager-token", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		connections.Add(1)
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
			method, _ := req["method"].(string)
			var result any = map[string]any{}
			switch method {
			case "Target.getTargets":
				result = map[string]any{"targetInfos": []any{map[string]any{"targetId": "tab", "type": "page", "url": "about:blank"}}}
			case "Target.attachToTarget":
				result = map[string]any{"sessionId": "session"}
			}
			_ = conn.Write(context.Background(), websocket.MessageText, mustJSON(map[string]any{"id": req["id"], "result": result}))
		}
	})
	return server.URL, ws, &connections
}

func TestManagerProfileKeyAndLiveInvalidation(t *testing.T) {
	manager := NewManager()
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	if got := ProfileKey(""); got != filepathClean(home) {
		t.Fatalf("empty ProfileKey = %q", got)
	}
	first := &Supervisor{taskID: "first", active: true, stop: make(chan struct{}), done: make(chan struct{})}
	second := &Supervisor{taskID: "second", active: true, stop: make(chan struct{}), done: make(chan struct{})}
	close(first.done)
	close(second.done)
	manager.supervisors[manager.supervisorKey(home, "first")] = first
	manager.supervisors[manager.supervisorKey(home, "second")] = second
	manager.SetLive(home, "http://127.0.0.1:9333")
	if manager.Supervisor(home, "first") != nil || manager.Supervisor(home, "second") != nil {
		t.Fatal("SetLive left a task supervisor attached")
	}
	select {
	case <-first.stop:
	default:
		t.Fatal("first supervisor was not stopped")
	}
	select {
	case <-second.stop:
	default:
		t.Fatal("second supervisor was not stopped")
	}
}

func filepathClean(path string) string {
	cleaned, _ := filepath.Abs(path)
	return filepath.Clean(cleaned)
}

func TestManagerReusesResolvedSupervisor(t *testing.T) {
	discovery, ws, connections := supervisorFixture(t)
	manager := NewManager()
	home := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	first, err := manager.EnsureSupervisor(ctx, home, "task", discovery)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Stop()
	second, err := manager.EnsureSupervisor(ctx, home, "task", discovery)
	if err != nil {
		t.Fatal(err)
	}
	if first != second || first.Endpoint() != ws || connections.Load() != 1 {
		t.Fatalf("supervisor was rebuilt: same=%v endpoint=%q connections=%d", first == second, first.Endpoint(), connections.Load())
	}
}

func TestSupervisorStopIsSafeUnderReconnect(t *testing.T) {
	discovery, _, _ := supervisorFixture(t)
	supervisor, err := StartSupervisor(context.Background(), "task", discovery, SupervisorOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var stopped atomic.Bool
	go func() {
		supervisor.Stop()
		stopped.Store(true)
	}()
	go supervisor.Stop()
	deadline := time.Now().Add(3 * time.Second)
	for !stopped.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !stopped.Load() {
		t.Fatal("Stop deadlocked")
	}
	select {
	case <-supervisor.Done():
	case <-time.After(time.Second):
		t.Fatal("supervisor did not exit")
	}
}
