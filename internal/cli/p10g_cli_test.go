package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestACPSessionLoadViaStdio(t *testing.T) {
	home := p9aHome(t)
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err = db.SQL.Exec(`INSERT INTO sessions (id, source, created_source, title, cwd, started_at, last_activity_at, message_count, archived, hidden)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, 0)`, "acp-cli-load", "acp", "", "CLI load", proj, 100, 200, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "acp-cli-load", Role: "user", Content: "cli hello", Timestamp: 101}); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	req := `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":1}}` + "\n" +
		`{"jsonrpc":"2.0","id":1,"method":"session/load","params":{"sessionId":"acp-cli-load","cwd":` + jsonString(proj) + `,"mcpServers":[]}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"session/list","params":{}}` + "\n"
	code, so, se := runWithStdin(req, "acp")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	var sawUpdate, sawLoad, sawList bool
	for _, line := range strings.Split(strings.TrimSuffix(so, "\n"), "\n") {
		var frame map[string]any
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			t.Fatal(err)
		}
		if method, _ := frame["method"].(string); method == "session/update" {
			sawUpdate = true
			params := frame["params"].(map[string]any)
			if params["sessionId"] != "acp-cli-load" {
				t.Fatalf("update %s", line)
			}
			continue
		}
		id, _ := frame["id"].(float64)
		if id == 1 {
			sawLoad = true
			result := frame["result"].(map[string]any)
			if _, ok := result["modes"]; !ok {
				t.Fatalf("load %s", line)
			}
			if _, ok := frame["error"]; ok {
				t.Fatalf("load error %s", line)
			}
		}
		if id == 2 {
			sawList = true
			sessions := frame["result"].(map[string]any)["sessions"].([]any)
			if len(sessions) != 1 {
				t.Fatalf("list filters loosened: %s", line)
			}
		}
	}
	if !sawUpdate || !sawLoad || !sawList {
		t.Fatalf("missing frames update=%v load=%v list=%v stdout=%q", sawUpdate, sawLoad, sawList, so)
	}
}

func jsonString(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}
