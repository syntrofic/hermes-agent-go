package tools

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestDeferredOfficialCatalog(t *testing.T) {
	var cases []struct {
		Name         string
		Args, Result map[string]any
	}
	b, err := os.ReadFile("../../testdata/golden/oracle/deferred_local.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) != 13 {
		t.Fatalf("missing cases: %d", len(cases))
	}
	env := p5env(t)
	for _, c := range cases {
		args, err := json.Marshal(c.Args)
		if err != nil {
			t.Fatal(err)
		}
		got := asMap(t, Dispatch(c.Name, string(args), env))
		if !reflect.DeepEqual(got, c.Result) {
			for k, want := range c.Result {
				if !reflect.DeepEqual(got[k], want) {
					t.Errorf("%s %s %s: got %.1000v want %.1000v", c.Name, args, k, got[k], want)
				}
			}
			if len(got) != len(c.Result) {
				t.Errorf("%s: unexpected fields: %.500v", args, got)
			}
		}
	}
}

func TestDeferredProcessScope(t *testing.T) {
	env := p5env(t)
	id := backgroundTestProc(t, env, map[string]any{"command": "printf deferred-ok"})
	args := map[string]any{"name": "process_manage", "arguments": map[string]any{"action": "wait", "session_id": id, "timeout": 5}}
	restricted := env
	restricted.ValidNames = []string{"terminal", "tool_call", "tool_search", "tool_describe"}
	if got := asMap(t, ToolCall(args, restricted)); got["error"] == nil || got["output"] != nil {
		t.Fatal(got)
	}
	if got := asMap(t, ToolSearch(map[string]any{"queries": "process_manage"}, restricted)); got["total_available"] != float64(0) {
		t.Fatal(got)
	}
	restricted.ValidNames = append(restricted.ValidNames, "process_manage")
	if got := ToolCall(args, restricted); !strings.Contains(got, "directly-listed tool") {
		t.Fatal(got)
	}
	if got := asMap(t, ToolCall(args, env)); got["status"] != "exited" || got["output"] != "deferred-ok" {
		t.Fatal(got)
	}
	if got := asMap(t, ToolCall(map[string]any{"name": "process_manage"}, env)); got["constraint"] != "required" || got["parameters"] == nil {
		t.Fatal(got)
	}
}
