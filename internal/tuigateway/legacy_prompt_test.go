package tuigateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestLegacyConversation(t *testing.T) {
	for _, wire := range []string{"stdio", "websocket"} {
		t.Run(wire, func(t *testing.T) { testLiveWire(t, wire) })
	}
}

func testLiveWire(t *testing.T, wire string) {
	type frame = map[string]any
	resetLiveSessions()
	defer resetLiveSessions()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("OPENAI_API_KEY", "test-only")
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("model: mock-model\n"), 0600); err != nil {
		t.Fatal(err)
	}
	requests := make(chan []string, 8)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		var texts []string
		for _, m := range req.Messages {
			if m.Role != "system" {
				texts = append(texts, m.Content)
			}
		}
		requests <- texts
		w.Header().Set("Content-Type", "text/event-stream")
		if len(texts) > 0 && texts[len(texts)-1] == "hold" {
			select {
			case <-r.Context().Done():
			case <-time.After(8 * time.Second):
			}
			return
		}
		for _, part := range []string{"hi", "!"} {
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", part)
			w.(http.Flusher).Flush()
		}
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer model.Close()
	t.Setenv("OPENAI_BASE_URL", model.URL)
	t.Setenv("CUSTOM_BASE_URL", model.URL)
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	var read func() frame
	var write func(frame)
	done := make(chan struct{})
	if wire == "stdio" {
		client, server := net.Pipe()
		deadline, _ := ctx.Deadline()
		client.SetDeadline(deadline)
		server.SetDeadline(deadline)
		go func() { defer close(done); defer server.Close(); _ = Serve(server, server) }()
		defer func() { client.Close(); <-done }()
		enc, dec := json.NewEncoder(client), json.NewDecoder(client)
		read = func() frame {
			t.Helper()
			var f frame
			if err := dec.Decode(&f); err != nil {
				t.Fatal(err)
			}
			return f
		}
		write = func(f frame) {
			t.Helper()
			if err := enc.Encode(f); err != nil {
				t.Fatal(err)
			}
		}
	} else {
		ws := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer close(done)
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.CloseNow()
			(Conn{Epoch: NewReplayEpoch(), Heartbeat: true}).ServeWebSocket(ctx, conn)
		}))
		defer ws.Close()
		client, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ws.URL, "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { client.CloseNow(); <-done }()
		read = func() frame {
			t.Helper()
			_, data, err := client.Read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var f frame
			if err = json.Unmarshal(data, &f); err != nil {
				t.Fatal(err)
			}
			return f
		}
		write = func(f frame) {
			t.Helper()
			data, _ := json.Marshal(f)
			if err := client.Write(ctx, websocket.MessageText, data); err != nil {
				t.Fatal(err)
			}
		}
	}
	var n int
	rpc := func(method string, p frame, code int) frame {
		t.Helper()
		n++
		write(frame{"jsonrpc": "2.0", "id": n, "method": method, "params": p})
		resp := read()
		if resp["id"] != float64(n) {
			t.Fatalf("%s out of order: %v", method, resp)
		}
		if code != 0 {
			if e, ok := resp["error"].(frame); !ok || e["code"] != float64(code) {
				t.Fatalf("%s want %d, got %v", method, code, resp)
			}
			return nil
		}
		if resp["error"] != nil {
			t.Fatalf("%s: %v", method, resp["error"])
		}
		return resp["result"].(frame)
	}
	event := func(kind string) frame {
		t.Helper()
		r := read()
		p, ok := r["params"].(frame)
		if !ok || p["type"] != kind {
			t.Fatalf("want %s, got %v", kind, r)
		}
		return p["payload"].(frame)
	}
	event("gateway.ready")
	created := rpc("session.create", frame{"cwd": dir, "source": "tui", "title": "live"}, 0)
	id, key := created["session_id"], created["stored_session_id"]
	arg := func() frame { return frame{"session_id": id} }
	rpc("session.branch", arg(), 4008)
	rpc("session.cwd.set", frame{"session_id": id, "cwd": dir}, 0)
	event("session.info")
	checkRequest := func(want []string) {
		t.Helper()
		select {
		case got := <-requests:
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("model got %v, want %v", got, want)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	turn := func(text string, want []string, extras frame) {
		t.Helper()
		p := frame{"session_id": id, "text": text}
		for k, v := range extras {
			p[k] = v
		}
		if rpc("prompt.submit", p, 0)["status"] != "streaming" {
			t.Fatal("missing receipt")
		}
		event("message.start")
		if got := event("message.delta")["text"].(string) + event("message.delta")["text"].(string); got != "hi!" {
			t.Fatal(got)
		}
		if end := event("message.complete"); end["status"] != "complete" || end["text"] != "hi!" {
			t.Fatal(end)
		}
		checkRequest(want)
	}
	turn("first", []string{"first"}, nil)
	turn("second", []string{"first", "hi!", "second"}, nil)
	h := rpc("session.history", arg(), 0)
	if h["count"] != float64(4) {
		t.Fatal(h)
	}
	msg := h["messages"].([]any)
	if msg[0].(frame)["text"] != "first" {
		t.Fatal(h)
	}
	first, second := msg[0].(frame)["row_id"], msg[2].(frame)["row_id"]
	rpc("prompt.submit", frame{"session_id": id, "text": "edit", "truncate_before_row_id": first}, 4029)
	rpc("prompt.submit", frame{"session_id": id, "text": "edit", "truncate_before_row_id": first, "confirm_truncate": true}, 4028)
	rpc("prompt.submit", frame{"session_id": id, "text": "edit", "truncate_before_row_id": second, "truncate_before_user_ordinal": 0, "confirm_truncate": true}, 4030)
	bp := frame{"session_id": id, "count": 2, "idempotency_key": "branch1"}
	branch := rpc("session.branch", bp, 0)
	if branch["parent"] != key || branch["message_count"] != float64(2) || branch["session_id"] != rpc("session.branch", bp, 0)["session_id"] {
		t.Fatal(branch)
	}
	turn("edited", []string{"first", "hi!", "edited"}, frame{"truncate_before_row_id": second, "confirm_truncate": true})
	if rpc("session.undo", arg(), 0)["removed"] != float64(2) {
		t.Fatal("undo")
	}
	if h := rpc("session.history", arg(), 0); h["count"] != float64(2) {
		t.Fatal(h)
	}
	path := rpc("session.save", arg(), 0)["file"].(string)
	data, err := os.ReadFile(path)
	if err != nil || !json.Valid(data) {
		t.Fatal("invalid export", err)
	}
	rpc("session.close", arg(), 0)
	resumed := rpc("session.resume", frame{"session_id": key}, 0)
	if resumed["message_count"] != float64(2) {
		t.Fatal(resumed)
	}
	id = resumed["session_id"]
	turn("third", []string{"first", "hi!", "third"}, nil)
	rpc("prompt.submit", frame{"session_id": id, "text": "hold"}, 0)
	event("message.start")
	checkRequest([]string{"first", "hi!", "third", "hi!", "hold"})
	rpc("prompt.submit", frame{"session_id": id, "text": "busy"}, 4009)
	rpc("session.interrupt", arg(), 0)
	if e := event("message.complete"); e["status"] != "interrupted" {
		t.Fatal(e)
	}
	rpc("session.close", arg(), 0)
}
