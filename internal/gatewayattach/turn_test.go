package gatewayattach_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
)

type frame = map[string]any

type gatewayClient struct {
	t   *testing.T
	ctx context.Context
	ws  *websocket.Conn
	n   int
}

func (g *gatewayClient) read() frame {
	g.t.Helper()
	_, raw, err := g.ws.Read(g.ctx)
	if err != nil {
		g.t.Fatal(err)
	}
	var f frame
	if err = json.Unmarshal(raw, &f); err != nil {
		g.t.Fatal(err)
	}
	return f
}
func (g *gatewayClient) request(method string, p frame) frame {
	g.t.Helper()
	g.n++
	b, _ := json.Marshal(frame{"jsonrpc": "2.0", "id": g.n, "method": method, "params": p})
	if err := g.ws.Write(g.ctx, websocket.MessageText, b); err != nil {
		g.t.Fatal(err)
	}
	f := g.read()
	if f["id"] != float64(g.n) {
		g.t.Fatalf("%s: out of order frame %v", method, f["method"])
	}
	return f
}
func (g *gatewayClient) call(method string, p frame) frame {
	g.t.Helper()
	f := g.request(method, p)
	result, ok := f["result"].(frame)
	if !ok {
		g.t.Fatalf("%s: %v", method, f["error"])
	}
	return result
}
func attachClient(t *testing.T, dir string) *gatewayClient {
	t.Helper()
	res, err := gatewayattach.Attach(dir, false, false, time.Second)
	if err != nil || res.Ticket == "" {
		t.Fatalf("attach failed: %v %s", err, res)
	}
	url, protos := gatewayattach.WSTarget(*res.Receipt.Endpoint, res.Ticket)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	t.Cleanup(cancel)
	ws, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{Subprotocols: protos})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.CloseNow() })
	g := &gatewayClient{t, ctx, ws, 0}
	ready := g.read()["params"].(frame)
	if ready["type"] != "gateway.ready" || ready["payload"].(frame)["session_authority"] != true {
		t.Fatal("missing authority")
	}
	return g
}
func TestAuthorityConversation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("OPENAI_API_KEY", "sk-test-only")
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("model: mock-model\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var calls [][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct{ Role, Content string }
		}
		if e := json.NewDecoder(r.Body).Decode(&req); e != nil {
			t.Error(e)
			return
		}
		var parts []string
		for _, m := range req.Messages {
			if m.Role != "system" {
				parts = append(parts, m.Content)
			}
		}
		mu.Lock()
		calls = append(calls, parts)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if parts[len(parts)-1] == "wait" {
			select {
			case <-r.Context().Done():
			case <-time.After(8 * time.Second):
			}
			return
		}
		for _, delta := range []string{"he", "llo"} {
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", delta)
			w.(http.Flusher).Flush()
		}
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	t.Setenv("OPENAI_BASE_URL", srv.URL)
	t.Setenv("CUSTOM_BASE_URL", srv.URL)
	start := func() *gatewayattach.Owner {
		o, e := gatewayattach.StartRuntime(dir)
		if e != nil {
			t.Fatal(e)
		}
		return o
	}
	owner := start()
	defer func() { owner.Stop() }()
	g := attachClient(t, dir)
	desc := g.call("runtime.describe", frame{})
	if desc["profile_id"] == "" || desc["session_create"] == nil {
		t.Fatal("missing description")
	}
	if f := g.request("runtime.describe", frame{"wrong": true}); f["error"] == nil {
		t.Fatal("unknown parameter accepted")
	}
	create := frame{"request_id": "new-1", "source": "tui", "cwd": dir, "client_env": frame{"NODE_AUTH_TOKEN": "private-test"}}
	snap := g.call("session.create", create)
	key := snap["session_id"].(string)
	raw, _ := json.Marshal(snap)
	if strings.Contains(string(raw), "private-test") {
		t.Fatal("client env echoed")
	}
	if key == "" || g.call("session.create", create)["session_id"] != key {
		t.Fatal("retry created a second session")
	}
	if g.request("session.create", frame{"request_id": "new-1", "source": "cli"})["error"] == nil {
		t.Fatal("reused key with different body")
	}
	submit := func(text string) frame {
		p := frame{"session_id": key, "input_id": "input-" + text, "text": text}
		receipt := g.call("prompt.submit", p)
		var delta string
		for _, kind := range []string{"message.start", "message.delta", "message.delta", "message.complete"} {
			ev := g.read()["params"].(frame)
			if ev["type"] != kind || ev["admission_id"] != receipt["admission_id"] {
				t.Fatalf("event %v, wanted %s", ev["type"], kind)
			}
			payload := ev["payload"].(frame)
			if kind == "message.delta" {
				delta += payload["text"].(string)
			}
			if kind == "message.complete" && (payload["status"] != "complete" || payload["text"] != "hello") {
				t.Fatal(payload["status"])
			}
		}
		if delta != "hello" {
			t.Fatalf("delta %q", delta)
		}
		saved := g.call("prompt.receipt", frame{"session_id": key, "admission_id": receipt["admission_id"]})
		if saved["status"] != "terminal" || saved["outcome"] != "completed" {
			t.Fatal(saved)
		}
		if got := g.call("prompt.submit", p); !reflect.DeepEqual(got, saved) {
			t.Fatal("retry receipt changed")
		}
		return saved
	}
	first := submit("alpha")
	replay := g.call("session.events.since", frame{"session_id": key, "last_sequence": 1})
	if replay["count"] != float64(3) {
		t.Fatal("bad replay")
	}
	g.ws.CloseNow()
	owner.Stop()
	owner = start()
	g = attachClient(t, dir)
	resumed := g.call("session.resume", frame{"session_id": key, "display_projection": true})
	if resumed["message_count"] != float64(2) {
		t.Fatal("history lost")
	}
	if f := g.call("prompt.receipt", frame{"session_id": key, "admission_id": first["admission_id"]}); f["outcome"] != "completed" {
		t.Fatal("receipt lost")
	}
	submit("beta")
	mu.Lock()
	if !reflect.DeepEqual(calls, [][]string{{"alpha"}, {"alpha", "hello", "beta"}}) {
		t.Errorf("incorrect replay %v", calls)
	}
	mu.Unlock()
	r := g.call("prompt.submit", frame{"session_id": key, "input_id": "waiting", "text": "wait"})
	if ev := g.read()["params"].(frame); ev["type"] != "message.start" {
		t.Fatal("missing start")
	}
	if g.request("session.interrupt", frame{"session_id": key, "execution_generation": -1})["error"] == nil {
		t.Fatal("accepted stale interrupt")
	}
	g.call("session.interrupt", frame{"session_id": key, "execution_generation": r["execution_generation"]})
	if ev := g.read()["params"].(frame); ev["payload"].(frame)["status"] != "interrupted" {
		t.Fatal("missing cancellation")
	}
	detached := g.call("session.detach", frame{"session_id": key, "subscription_id": resumed["subscription_id"]})
	if detached["detached"] != true {
		t.Fatal(detached)
	}
}
