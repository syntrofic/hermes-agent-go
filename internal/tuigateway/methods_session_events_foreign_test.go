package tuigateway

import (
	"encoding/json"
	"testing"
)

func TestOracleTUISessionEventsForeign(t *testing.T) {
	replayOracleTUISuite(t, "tui_session_events_foreign", func(t *testing.T, env oracleTUIEnv) {
		resetEventsReplayEpochForTest()
	})
}

func TestSessionControlLive(t *testing.T) {
	resetLiveSessions()
	t.Cleanup(resetLiveSessions)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("HERMES_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	conn := Conn{Epoch: "0123456789abcdef0123456789abcdef"}
	raw := conn.HandleLine(`{"jsonrpc":"2.0","id":1,"method":"session.create","params":{"source":"tui"}}`)
	var resp map[string]any
	if err := json.Unmarshal(marshalNoEscape(raw), &resp); err != nil {
		t.Fatal(err)
	}
	sid := resp["result"].(map[string]any)["session_id"].(string)

	raw = conn.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"session.control.read","params":{"session_id":"` + sid + `"}}`)
	if err := json.Unmarshal(marshalNoEscape(raw), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["error"] != nil {
		t.Fatalf("control.read %#v", resp)
	}

	raw = conn.HandleLine(`{"jsonrpc":"2.0","id":3,"method":"session.control","params":{"session_id":"` + sid + `","action":"goal.pause"}}`)
	if err := json.Unmarshal(marshalNoEscape(raw), &resp); err != nil {
		t.Fatal(err)
	}
	d := resp["result"].(map[string]any)["dispatch"].(map[string]any)
	if d["output"] != "No goal set." {
		t.Fatalf("dispatch %#v", resp)
	}

	raw = conn.HandleLine(`{"jsonrpc":"2.0","id":4,"method":"session.control.read","params":{"session_id":"nope"}}`)
	if err := json.Unmarshal(marshalNoEscape(raw), &resp); err != nil {
		t.Fatal(err)
	}
	if int(resp["error"].(map[string]any)["code"].(float64)) != 4001 {
		t.Fatalf("miss %#v", resp)
	}
}
