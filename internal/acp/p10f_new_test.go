package acp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestSessionNewEphemeralAndListUnchanged(t *testing.T) {
	home := p10cHome(t)
	cwd := filepath.Join(home, "proj")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	req := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":` + mustJSON(t, cwd) + `,"mcpServers":[]}}` + "\n" +
		`{"jsonrpc":"2.0","id":3,"method":"session/list","params":{}}` + "\n"
	var out bytes.Buffer
	if err := Serve(strings.NewReader(req), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("want 3 lines, got %q", out.String())
	}

	var created struct {
		Result map[string]any `json:"result"`
		Error  *rpcError      `json:"error"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &created); err != nil {
		t.Fatal(err)
	}
	if created.Error != nil {
		t.Fatalf("session/new error %+v", created.Error)
	}
	sid, _ := created.Result["sessionId"].(string)
	if !looksLikeUUID(sid) {
		t.Fatalf("sessionId %q", sid)
	}
	if _, ok := created.Result["models"]; ok {
		t.Fatalf("models must be omitted with no configured model: %s", lines[1])
	}
	if _, ok := created.Result["_meta"]; ok {
		t.Fatalf("_meta must be omitted for an unpersisted probe: %s", lines[1])
	}
	modes := created.Result["modes"].(map[string]any)
	if modes["currentModeId"] != "default" {
		t.Fatalf("modes %#v", modes)
	}
	ids := []string{}
	for _, raw := range modes["availableModes"].([]any) {
		m := raw.(map[string]any)
		ids = append(ids, m["id"].(string))
	}
	if strings.Join(ids, ",") != "default,accept_edits,dont_ask" {
		t.Fatalf("availableModes %v", ids)
	}

	var listed struct {
		Result ListSessionsResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Result.Sessions) != 0 {
		t.Fatalf("official empty probes must not appear in session/list, got %+v", listed.Result.Sessions)
	}
	if store.Exists(store.DefaultPath(home)) {
		t.Fatal("session/new must not create state.db for an empty editor probe")
	}
}

func TestSessionNewDoesNotLoosenCatalogFilter(t *testing.T) {
	home := p10cHome(t)
	db := openFixture(t, home)
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	insertSession(t, db, "acp-with-messages", "acp", "", "Existing", proj, 100, 200, 2)
	insertSession(t, db, "acp-empty-row", "acp", "", "Empty", proj, 80, 90, 0)
	_ = db.Close()

	req := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":` + mustJSON(t, proj) + `,"mcpServers":[]}}` + "\n" +
		`{"jsonrpc":"2.0","id":3,"method":"session/list","params":{}}` + "\n"
	var out bytes.Buffer
	if err := Serve(strings.NewReader(req), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	var created struct {
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &created); err != nil {
		t.Fatal(err)
	}
	sid := created.Result["sessionId"].(string)
	var listed struct {
		Result ListSessionsResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Result.Sessions) != 1 || listed.Result.Sessions[0].SessionID != "acp-with-messages" {
		t.Fatalf("catalog filter loosened: %+v", listed.Result.Sessions)
	}
	for _, s := range listed.Result.Sessions {
		if s.SessionID == sid {
			t.Fatal("new empty session appeared in list")
		}
	}
}

func TestSessionLoadStaysMethodNotFound(t *testing.T) {
	p10cHome(t)
	req := `{"jsonrpc":"2.0","id":1,"method":"session/load","params":{"sessionId":"x","cwd":"."}}` + "\n"
	var out bytes.Buffer
	if err := Serve(strings.NewReader(req), &out); err != nil {
		t.Fatal(err)
	}
	var resp map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &resp); err != nil {
		t.Fatal(err)
	}
	errObj := resp["error"].(map[string]any)
	if errObj["code"].(float64) != -32601 || errObj["message"] != "Method not found" {
		t.Fatalf("error %v", errObj)
	}
}

func looksLikeUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if c >= '0' && c <= '9' || c >= 'a' && c <= 'f' {
			continue
		}
		return false
	}
	return true
}
