package tuigateway

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/botdesktop"
)

func TestDisplayRPCOwnership(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir)
	t.Setenv("TERMINAL_ENV", "local")
	desk := botdesktop.New(dir)
	c := Conn{LocalOperator: true}
	other := Conn{}
	notices := make(chan map[string]any, 16)
	stop := c.bindTransport(context.Background(), func(v any) error {
		notices <- v.(map[string]any)["params"].(map[string]any)
		return nil
	})
	defer stop()
	disconnect := other.bindTransport(context.Background(), func(v any) error { return nil })
	defer disconnect()
	rpc := func(conn Conn, name string, p map[string]any, code int) map[string]any {
		t.Helper()
		r := conn.HandleRequest(map[string]any{"method": name, "id": 1, "params": p}).(rpcResponse)
		if code == 0 {
			if r.Error != nil {
				t.Fatal(name, r.Error)
			}
			return r.Result.(map[string]any)
		}
		if r.Error == nil || r.Error.Code != code {
			t.Fatalf("%s unexpected response: %+v", name, r)
		}
		return nil
	}
	status := rpc(c, "display.status", nil, 0)
	if status["profile_key"] != desk.Home || status["running"] != false {
		t.Fatal(status)
	}
	if p := rpc(c, "display.thumbnail", nil, 0); p["data_url"] != nil {
		t.Fatal("absent display returned data")
	}
	rpc(c, "display.observe", nil, 5300)
	rpc(c, "display.lease.acquire", nil, 5300)
	rpc(c, "display.lease.acquire", map[string]any{"viewer_id": "made-up"}, 5300)
	rpc(c, "display.lease.release", map[string]any{"viewer_id": "made-up"}, 5300)
	rpc(c, "display.switchSandboxImage", nil, 5300)
	if runtime.GOOS != "linux" {
		rpc(c, "display.start", nil, 5300)
		rpc(c, "display.install", nil, 5300)
	}
	for _, name := range []string{"display.start", "display.stop", "display.install", "display.switchSandboxImage", "voice.record", "voice.tts"} {
		p := map[string]any{}
		if name == "voice.tts" {
			p["text"] = "denied"
		}
		rpc(other, name, p, 4001)
	}
	viewer, e := c.transport.mintViewer("made-up")
	if e != nil || viewer == "made-up" {
		t.Fatal("viewer was not freshly minted")
	}
	if again, _ := c.transport.mintViewer(viewer); again != viewer {
		t.Fatal("viewer not reused")
	}
	if id, _ := other.transport.mintViewer(viewer); id == viewer {
		t.Fatal("another connection reused viewer")
	}
	rpc(other, "display.lease.acquire", map[string]any{"viewer_id": viewer}, 5300)
	rpc(c, "display.lease.acquire", map[string]any{"viewer_id": viewer, "reason": "help"}, 0)
	event := func(want string) {
		t.Helper()
		select {
		case m := <-notices:
			if m["type"] != "display.lease" {
				t.Fatal(m)
			}
			lease := m["payload"].(map[string]any)["lease"].(map[string]any)
			if lease["holder"] != want || lease["viewer_id"] != nil {
				t.Fatal("lease owner exposed")
			}
			if b, _ := json.Marshal(m); strings.Contains(string(b), viewer) {
				t.Fatal("viewer leaked")
			}
		case <-time.After(4 * time.Second):
			t.Fatal("no lease notification")
		}
	}
	event("human")
	rpc(c, "display.stop", nil, 5300)
	rpc(c, "display.lease.release", nil, 5300)
	if thumb := rpc(c, "display.thumbnail", nil, 0); thumb["suppressed"] != "human_has_control" {
		t.Fatal("private thumbnail exposed")
	}
	rpc(c, "display.lease.release", map[string]any{"viewer_id": viewer}, 0)
	event("agent")
	if result := rpc(c, "display.stop", nil, 0); result["stopped"] != false {
		t.Fatal("stopped a foreign display")
	}
}
