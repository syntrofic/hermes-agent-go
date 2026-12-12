package tuigateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestOracleTUISessionMutators(t *testing.T) {
	replayOracleTUISuite(t, "tui_session_mutators", func(t *testing.T, env oracleTUIEnv) {
		resetLiveSessions()
	})
}

func TestSessionMutatorsLive(t *testing.T) {
	resetLiveSessions()
	t.Cleanup(resetLiveSessions)
	home := t.TempDir()
	hh := filepath.Join(home, ".hermes")
	if err := os.MkdirAll(hh, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("HERMES_HOME", hh)
	wd := t.TempDir()
	t.Chdir(wd)

	conn := Conn{Epoch: "0123456789abcdef0123456789abcdef"}
	raw := conn.HandleLine(`{"jsonrpc":"2.0","id":1,"method":"session.create","params":{"source":"tui","title":"orig"}}`)
	var resp map[string]any
	mustMutJSON(t, raw, &resp)
	sid := resp["result"].(map[string]any)["session_id"].(string)
	key := resp["result"].(map[string]any)["stored_session_id"].(string)

	raw = conn.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"session.title","params":{"session_id":"` + sid + `","title":"new-title"}}`)
	mustMutJSON(t, raw, &resp)
	if resp["result"].(map[string]any)["title"] != "new-title" {
		t.Fatalf("title set %#v", resp)
	}

	raw = conn.HandleLine(`{"jsonrpc":"2.0","id":3,"method":"session.title","params":{"session_id":"` + sid + `"}}`)
	mustMutJSON(t, raw, &resp)
	tr := resp["result"].(map[string]any)
	if tr["title"] != "new-title" || tr["session_key"] != key {
		t.Fatalf("title read %#v", resp)
	}

	raw = conn.HandleLine(`{"jsonrpc":"2.0","id":4,"method":"session.set_hidden","params":{"session_id":"` + sid + `","hidden":true}}`)
	mustMutJSON(t, raw, &resp)
	if resp["result"].(map[string]any)["hidden"] != true {
		t.Fatalf("hidden %#v", resp)
	}

	raw = conn.HandleLine(`{"jsonrpc":"2.0","id":5,"method":"session.archive","params":{"session_id":"` + sid + `","archived":true}}`)
	mustMutJSON(t, raw, &resp)
	if resp["result"].(map[string]any)["archived"] != true {
		t.Fatalf("archive %#v", resp)
	}

	cwdJSON, _ := json.Marshal(wd)
	raw = conn.HandleLine(`{"jsonrpc":"2.0","id":6,"method":"session.workspace.move","params":{"session_key":"` + key + `","cwd":` + string(cwdJSON) + `}}`)
	mustMutJSON(t, raw, &resp)
	if resp["error"] != nil || resp["result"].(map[string]any)["cwd"] == nil {
		t.Fatalf("move %#v", resp)
	}

	raw = conn.HandleLine(`{"jsonrpc":"2.0","id":7,"method":"session.delete","params":{"session_id":"` + sid + `"}}`)
	mustMutJSON(t, raw, &resp)
	if int(resp["error"].(map[string]any)["code"].(float64)) != 4007 {
		t.Fatalf("delete runtime %#v", resp)
	}

	raw = conn.HandleLine(`{"jsonrpc":"2.0","id":8,"method":"session.delete","params":{"session_id":"` + key + `"}}`)
	mustMutJSON(t, raw, &resp)
	if int(resp["error"].(map[string]any)["code"].(float64)) != 4023 {
		t.Fatalf("delete key %#v", resp)
	}
}

func mustMutJSON(t *testing.T, raw any, out *map[string]any) {
	t.Helper()
	if err := json.Unmarshal(marshalNoEscape(raw), out); err != nil {
		t.Fatal(err)
	}
}
