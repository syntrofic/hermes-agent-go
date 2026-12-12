package cli

import (
	"encoding/json"
	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
	"strings"
	"testing"
)

func TestTicketChannel(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERMES_HOME", dir)
	if code, out, se := run("gateway", "tickets", "--probe"); code != 0 || se != "" || out != `{"protocol":1,"purposes":["native-http","native-profile-create","native-profile-registry","interactive"],"windows_service_session":false}`+"\n" {
		t.Fatalf("probe: %d %s %s", code, out, se)
	}
	if code, out, se := runWithStdin("", "gateway", "tickets", "--serve"); code != 5 || se != "" || !strings.Contains(out, `"code":"absent"`) {
		t.Fatalf("absent: %d %s %s", code, out, se)
	}
	owner, err := gatewayattach.StartRuntime(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Stop()
	if code, _, _ := run("gateway"); code != 1 {
		t.Fatalf("bare gateway displaced owner: %d", code)
	}
	input := strings.Join([]string{"{", "[]", `{"id":true}`, `{"id":2,"purpose":"unknown"}`, strings.Repeat("x", 65537),
		`{"id":3,"purpose":"interactive","profile":null}`, `{"id":4,"purpose":"native-http","profile":"../x"}`,
		`{"id":"test","purpose":"interactive"}`, `{"id":19,"purpose":"native-http"}`}, "\r\n")
	rc, out, se := runWithStdin(input, "gateway", "tickets", "--serve")
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if rc != 0 || se != "" || len(lines) != 10 {
		t.Fatalf("serve failed: %d %d", rc, len(lines))
	}
	seen := map[string]bool{}
	for i, line := range lines {
		var m map[string]any
		if e := json.Unmarshal([]byte(line), &m); e != nil {
			t.Fatalf("line %d: %v", i, e)
		}
		if i == 0 {
			if m["type"] != "hello" {
				t.Fatal("no handshake")
			}
			continue
		}
		if i < 8 {
			if m["ok"] != false || m["ticket"] != nil {
				t.Fatalf("bad refusal: %d", i)
			}
			continue
		}
		key, _ := m["ticket"].(string)
		if key == "" || seen[key] || m["expires_in"] != float64(30) {
			t.Fatalf("invalid ticket: %d", i)
		}
		seen[key] = true
	}
}
