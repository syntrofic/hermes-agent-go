package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestACPSessionNewViaStdioEphemeral(t *testing.T) {
	home := p9aHome(t)
	req := `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":1}}` + "\n" +
		`{"jsonrpc":"2.0","id":1,"method":"session/new","params":{"cwd":".","mcpServers":[]}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"session/list","params":{}}` + "\n"
	code, so, se := runWithStdin(req, "acp")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	lines := strings.Split(strings.TrimSuffix(so, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("want 3 NDJSON lines, got %q", so)
	}
	var created struct {
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &created); err != nil {
		t.Fatal(err)
	}
	sid, _ := created.Result["sessionId"].(string)
	if sid == "" {
		t.Fatalf("missing sessionId in %s", lines[1])
	}
	var listed struct {
		Result struct {
			Sessions []any `json:"sessions"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Result.Sessions) != 0 {
		t.Fatalf("list should stay empty, got %+v", listed.Result.Sessions)
	}
	if store.Exists(store.DefaultPath(home)) {
		t.Fatal("CLI session/new must not create state.db for an empty probe")
	}
}
