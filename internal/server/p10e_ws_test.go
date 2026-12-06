package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/syntrofic/hermes-agent-go/internal/tuigateway"
)

const p10eToken = "TESTONLY-p10e-session-token"

func startP10e(t *testing.T) *Server {
	t.Helper()
	t.Setenv("HERMES_HOME", t.TempDir())
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENROUTER_API_KEY", "")
	srv, err := Listen(Options{Host: "127.0.0.1", Port: 0, Token: p10eToken, Role: "serve"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv
}

func dialWS(t *testing.T, url string, origin string) (*websocket.Conn, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	t.Cleanup(cancel)
	opts := &websocket.DialOptions{HTTPClient: &http.Client{Timeout: 3 * time.Second}}
	if origin != "" {
		opts.HTTPHeader = http.Header{"Origin": []string{origin}}
	}
	c, _, err := websocket.Dial(ctx, url, opts)
	return c, err
}

func readJSON(t *testing.T, c *websocket.Conn) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	typ, data, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if typ != websocket.MessageText {
		t.Fatalf("type %v", typ)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("decode %s: %v", data, err)
	}
	return m
}

func writeJSONLine(t *testing.T, c *websocket.Conn, obj any) {
	t.Helper()
	b, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
}

func closeCode(err error) websocket.StatusCode {
	return websocket.CloseStatus(err)
}

func readClose(t *testing.T, url, origin string) error {
	t.Helper()
	c, err := dialWS(t, url, origin)
	if err != nil {
		return err
	}
	defer c.CloseNow()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _, err = c.Read(ctx)
	return err
}

func TestAPIWSRequiresToken(t *testing.T) {
	srv := startP10e(t)
	base := "ws://" + srv.Addr() + "/api/ws"
	err := readClose(t, base, "")
	if got := closeCode(err); got != WSCloseUnauthorized {
		t.Fatalf("missing token close %v want %d (%v)", got, WSCloseUnauthorized, err)
	}
	err = readClose(t, base+"?token=TESTONLY-wrong-token", "")
	if got := closeCode(err); got != WSCloseUnauthorized {
		t.Fatalf("wrong token close %v want %d (%v)", got, WSCloseUnauthorized, err)
	}
}

func TestAPIWSHandshakeAndCapabilities(t *testing.T) {
	srv := startP10e(t)
	url := "ws://" + srv.Addr() + "/api/ws?token=" + p10eToken
	c, err := dialWS(t, url, "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()

	ready := readJSON(t, c)
	if ready["method"] != "event" {
		t.Fatalf("ready envelope %#v", ready)
	}
	params := ready["params"].(map[string]any)
	if params["type"] != "gateway.ready" {
		t.Fatalf("type %#v", params)
	}
	payload := params["payload"].(map[string]any)
	if payload["change_events"] != true || payload["heartbeat"] != true {
		t.Fatalf("payload %#v", payload)
	}
	if _, ok := payload["session_authority"]; ok {
		t.Fatalf("this serve has no session authority: %#v", payload)
	}
	epoch, _ := payload["replay_epoch"].(string)
	if len(epoch) != 32 {
		t.Fatalf("replay_epoch %q", epoch)
	}

	writeJSONLine(t, c, map[string]any{"jsonrpc": "2.0", "id": "heartbeat-1", "method": "gateway.ping", "params": map[string]any{}})
	pongHB := readJSON(t, c)
	if pongHB["id"] != "heartbeat-1" {
		t.Fatalf("id %#v", pongHB)
	}
	if pongHB["result"].(map[string]any)["ok"] != true {
		t.Fatalf("gateway.ping %#v", pongHB)
	}

	writeJSONLine(t, c, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping", "params": map[string]any{}})
	pong := readJSON(t, c)
	if pong["result"].(map[string]any)["pong"] != true {
		t.Fatalf("ping %#v", pong)
	}

	writeJSONLine(t, c, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "gateway.capabilities", "params": map[string]any{}})
	caps := readJSON(t, c)
	if caps["result"].(map[string]any)["per_session_exclusive_submit"] != true {
		t.Fatalf("capabilities %#v", caps)
	}

	writeJSONLine(t, c, map[string]any{"jsonrpc": "2.0", "id": 3, "method": "client.capabilities", "params": map[string]any{"server_requests": true}})
	client := readJSON(t, c)
	res := client["result"].(map[string]any)
	if res["client_activity"] != true || res["declines_not_shown"] != true || res["canonical_clarify_batch"] != true {
		t.Fatalf("client.capabilities %#v", res)
	}
	got := res["server_requests"].([]any)
	if len(got) != len(tuigateway.ServerRequests) || got[0] != tuigateway.ServerRequests[0] {
		t.Fatalf("server_requests %#v", got)
	}

	writeJSONLine(t, c, map[string]any{"jsonrpc": "2.0", "id": "1", "method": "no.such.method", "params": map[string]any{}})
	unk := readJSON(t, c)
	errObj := unk["error"].(map[string]any)
	if errObj["code"].(float64) != -32601 || errObj["message"] != "unknown method: no.such.method — not available on this Hermes backend" {
		t.Fatalf("unknown %#v", errObj)
	}

	writeJSONLine(t, c, map[string]any{"jsonrpc": "2.0", "id": 9, "method": "prompt.submit", "params": map[string]any{"session_id": "s", "text": "hi"}})
	prompt := readJSON(t, c)
	errPrompt := prompt["error"].(map[string]any)
	if errPrompt["code"].(float64) != 4001 || errPrompt["message"] != "session not found" {
		t.Fatalf("prompt.submit %#v", prompt)
	}
}

func TestAPIWSRejectsForeignOrigin(t *testing.T) {
	srv := startP10e(t)
	url := "ws://" + srv.Addr() + "/api/ws?token=" + p10eToken
	err := readClose(t, url, "http://example.com")
	if got := closeCode(err); got != WSCloseForbidden {
		t.Fatalf("origin close %v want %d (%v)", got, WSCloseForbidden, err)
	}
}

func TestAPIWSClosesWithServer(t *testing.T) {
	srv := startP10e(t)
	url := "ws://" + srv.Addr() + "/api/ws?token=" + p10eToken
	c, err := dialWS(t, url, "")
	if err != nil {
		t.Fatal(err)
	}
	_ = readJSON(t, c)
	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _, err = c.Read(ctx)
	if err == nil {
		t.Fatal("read after server close must fail")
	}
	c.CloseNow()
}

func TestWSReadyUnitTypography(t *testing.T) {
	// Package-level typography without a listen: official WS ready flags.
	frame, _ := json.Marshal((tuigateway.Conn{Epoch: "0123456789abcdef0123456789abcdef", Heartbeat: true}).ReadyNotification())
	var m map[string]any
	if err := json.Unmarshal(frame, &m); err != nil {
		t.Fatal(err)
	}
	payload := m["params"].(map[string]any)["payload"].(map[string]any)
	if payload["heartbeat"] != true {
		t.Fatalf("%s", frame)
	}
	if _, ok := payload["session_authority"]; ok {
		t.Fatalf("session_authority must stay unset: %s", frame)
	}
	skin, ok := payload["skin"].(map[string]any)
	if !ok {
		t.Fatalf("skin %v", payload["skin"])
	}
	want := tuigateway.SkinMap(tuigateway.DefaultSkin())
	if !skinMapsEqual(want, skin) {
		t.Fatalf("WS ready skin typography mismatch\nwant %#v\n got %#v", want, skin)
	}
}

func TestStdioGatewayPingStaysUnknown(t *testing.T) {
	resp := tuigateway.HandleRequest(map[string]any{"id": 1, "method": "gateway.ping", "params": map[string]any{}})
	b, _ := json.Marshal(resp)
	if !strings.Contains(string(b), "unknown method: gateway.ping") {
		t.Fatalf("%s", b)
	}
}

func skinMapsEqual(a, b map[string]any) bool {
	ab, err := json.Marshal(a)
	if err != nil {
		return false
	}
	bb, err := json.Marshal(b)
	if err != nil {
		return false
	}
	var ax, bx any
	if json.Unmarshal(ab, &ax) != nil || json.Unmarshal(bb, &bx) != nil {
		return false
	}
	return skinValueEqual(ax, bx)
}

func skinValueEqual(a, b any) bool {
	switch av := a.(type) {
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for k, v := range av {
			if !skinValueEqual(v, bv[k]) {
				return false
			}
		}
		return true
	default:
		return a == b
	}
}
