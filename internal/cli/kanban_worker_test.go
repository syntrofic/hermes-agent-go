package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func TestKanbanWorkerReceiptReconnect(t *testing.T) {
	fixtureHome(t)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		for {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var call struct {
				ID     int
				Method string
				Params map[string]any
			}
			if err = json.Unmarshal(raw, &call); err != nil {
				t.Error(err)
				return
			}
			n := requests.Add(1)
			switch n {
			case 1:
				if call.Method != "kanban.run" || call.Params["task_id"] != "task" || call.Params["run_id"] != float64(7) {
					t.Error("missing claim")
				}
				result := map[string]any{"session_id": "s", "receipt": map[string]any{"status": "started", "admission_id": "a"}}
				b, _ := json.Marshal(map[string]any{"id": call.ID, "result": result})
				if err = conn.Write(ctx, websocket.MessageText, b); err != nil {
					t.Error(err)
				}
			case 2:
				if call.Method != "prompt.receipt" {
					t.Error("duplicate run")
				}
				return
			case 3:
				if call.Method != "prompt.receipt" || call.Params["session_id"] != "s" || call.Params["admission_id"] != "a" {
					t.Error("lost admission")
				}
				b, _ := json.Marshal(map[string]any{"id": call.ID, "result": map[string]any{"status": "terminal"}})
				if err = conn.Write(ctx, websocket.MessageText, b); err != nil {
					t.Error(err)
				}
				return
			default:
				t.Error("extra RPC")
				return
			}
		}
	}))
	defer srv.Close()
	var diagnostics bytes.Buffer
	dial := func() (*sessionGateway, error) {
		return dialSessionGateway("ws"+strings.TrimPrefix(srv.URL, "http"), nil, 8192)
	}
	err := awaitKanbanOwner(kanban.WorkerClaim{RunID: 7, Board: "default", TaskID: "task", ClaimLock: "lock"}, &diagnostics, dial, time.Millisecond, time.Second)
	if err != nil || diagnostics.String() != "Session: s\n" || requests.Load() != 3 {
		t.Fatalf("%v %q %d", err, diagnostics.String(), requests.Load())
	}
	t.Setenv("HERMES_TUI_GATEWAY_URL", "ws://forbidden.invalid")
	if code := submitKanbanWorker("task", &diagnostics, &diagnostics); code != 1 || !strings.Contains(diagnostics.String(), "assigned local profile owner") {
		t.Fatal(code, diagnostics.String())
	}
}
