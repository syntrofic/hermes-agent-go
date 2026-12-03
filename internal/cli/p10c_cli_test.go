package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/acp"
)

func TestACPSessionListViaStdioEmpty(t *testing.T) {
	p9aHome(t)
	req := `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":1}}` + "\n" +
		`{"jsonrpc":"2.0","id":1,"method":"session/list","params":{}}` + "\n"
	code, so, se := runWithStdin(req, "acp")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	lines := strings.Split(strings.TrimSuffix(so, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 NDJSON lines, got %q", so)
	}
	var resp struct {
		Result acp.ListSessionsResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Result.Sessions == nil || len(resp.Result.Sessions) != 0 || resp.Result.NextCursor != "" {
		t.Fatalf("empty list %+v", resp.Result)
	}
}
