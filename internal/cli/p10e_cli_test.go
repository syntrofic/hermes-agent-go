package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestServeCLIAPIWSHandshake(t *testing.T) {
	base, _, wait := startLoopbackServeCLI(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	url := "ws" + base[len("http"):] + "/api/ws?token=" + p10bToken
	c, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPClient: &http.Client{Timeout: 5 * time.Second}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	_, data, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ready map[string]any
	if err := json.Unmarshal(data, &ready); err != nil {
		t.Fatal(err)
	}
	params := ready["params"].(map[string]any)
	if ready["method"] != "event" || params["type"] != "gateway.ready" {
		t.Fatalf("%s", data)
	}
	if params["payload"].(map[string]any)["heartbeat"] != true {
		t.Fatalf("ws ready %#v", params)
	}
	req, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping", "params": map[string]any{}})
	if err := c.Write(ctx, websocket.MessageText, req); err != nil {
		t.Fatal(err)
	}
	_, data, err = c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var pong map[string]any
	if err := json.Unmarshal(data, &pong); err != nil {
		t.Fatal(err)
	}
	if pong["result"].(map[string]any)["pong"] != true {
		t.Fatalf("ping %s", data)
	}
	// Closing the client then interrupting serve must not leave a process.
	c.CloseNow()
	_ = wait
}
