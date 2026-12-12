package tuigateway

import (
	"encoding/json"
	"testing"
)

func TestSessionLiveCloseInterruptActive(t *testing.T) {
	resetLiveSessions()
	t.Cleanup(resetLiveSessions)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("HERMES_HOME", t.TempDir())
	t.Chdir(t.TempDir())

	conn := Conn{Epoch: "0123456789abcdef0123456789abcdef"}
	raw := conn.HandleLine(`{"jsonrpc":"2.0","id":1,"method":"session.create","params":{"source":"tui","title":"live-close"}}`)
	var resp map[string]any
	if err := json.Unmarshal(marshalNoEscape(raw), &resp); err != nil {
		t.Fatal(err)
	}
	sid := resp["result"].(map[string]any)["session_id"].(string)

	raw = conn.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"session.active_list","params":{}}`)
	if err := json.Unmarshal(marshalNoEscape(raw), &resp); err != nil {
		t.Fatal(err)
	}
	sessions := resp["result"].(map[string]any)["sessions"].([]any)
	if len(sessions) != 1 {
		t.Fatalf("active_list want 1 got %#v", sessions)
	}
	row := sessions[0].(map[string]any)
	if row["id"] != sid || row["title"] != "live-close" || row["status"] != "starting" {
		t.Fatalf("active row %#v", row)
	}

	raw = conn.HandleLine(`{"jsonrpc":"2.0","id":3,"method":"session.interrupt","params":{"session_id":"` + sid + `"}}`)
	if err := json.Unmarshal(marshalNoEscape(raw), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["result"].(map[string]any)["status"] != "interrupted" {
		t.Fatalf("interrupt %#v", resp)
	}

	raw = conn.HandleLine(`{"jsonrpc":"2.0","id":4,"method":"session.close","params":{"session_id":"` + sid + `"}}`)
	if err := json.Unmarshal(marshalNoEscape(raw), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["result"].(map[string]any)["closed"] != true {
		t.Fatalf("close %#v", resp)
	}

	raw = conn.HandleLine(`{"jsonrpc":"2.0","id":5,"method":"session.active_list","params":{}}`)
	if err := json.Unmarshal(marshalNoEscape(raw), &resp); err != nil {
		t.Fatal(err)
	}
	sessions = resp["result"].(map[string]any)["sessions"].([]any)
	if len(sessions) != 0 {
		t.Fatalf("active after close %#v", sessions)
	}

	raw = conn.HandleLine(`{"jsonrpc":"2.0","id":6,"method":"session.close","params":{"session_id":"` + sid + `"}}`)
	if err := json.Unmarshal(marshalNoEscape(raw), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["result"].(map[string]any)["closed"] != false {
		t.Fatalf("second close %#v", resp)
	}

	raw = conn.HandleLine(`{"jsonrpc":"2.0","id":7,"method":"session.interrupt","params":{"session_id":"nope"}}`)
	if err := json.Unmarshal(marshalNoEscape(raw), &resp); err != nil {
		t.Fatal(err)
	}
	if int(resp["error"].(map[string]any)["code"].(float64)) != 4001 {
		t.Fatalf("interrupt miss %#v", resp)
	}
}
