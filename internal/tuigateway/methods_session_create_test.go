package tuigateway

import (
	"encoding/json"
	"testing"
)

func TestOracleTUISessionCreate(t *testing.T) {
	replayOracleTUISuite(t, "tui_session_create", func(t *testing.T, env oracleTUIEnv) {
		resetLiveSessions()
	})
}

func TestSessionCreateResumeLiveRoundtrip(t *testing.T) {
	resetLiveSessions()
	t.Setenv("HOME", t.TempDir())
	hh := t.TempDir()
	t.Setenv("HERMES_HOME", hh)
	t.Chdir(t.TempDir())

	conn := Conn{Epoch: "0123456789abcdef0123456789abcdef"}
	raw := conn.HandleLine(`{"jsonrpc":"2.0","id":1,"method":"session.create","params":{"source":"tui"}}`)
	var resp map[string]any
	if err := json.Unmarshal(marshalNoEscape(raw), &resp); err != nil {
		t.Fatal(err)
	}
	result := resp["result"].(map[string]any)
	sid := result["session_id"].(string)
	key := result["stored_session_id"].(string)
	if len(sid) != 8 {
		t.Fatalf("runtime id len: %q", sid)
	}
	if !mintedSessionKeyRe.MatchString(key) {
		t.Fatalf("stored key shape: %q", key)
	}

	raw2 := conn.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"session.resume","params":{"session_id":"` + key + `"}}`)
	if err := json.Unmarshal(marshalNoEscape(raw2), &resp); err != nil {
		t.Fatal(err)
	}
	result = resp["result"].(map[string]any)
	if result["session_id"] != sid {
		t.Fatalf("resume live by key: got %v want %s", result["session_id"], sid)
	}
	if result["stored_session_id"] != key {
		t.Fatalf("stored_session_id: %v", result["stored_session_id"])
	}
}
