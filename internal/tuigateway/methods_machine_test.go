package tuigateway

import (
	"encoding/json"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/hostfacts"
)

func TestOracleTUIMachine(t *testing.T) {
	replayOracleTUISuite(t, "tui_machine", func(t *testing.T, env oracleTUIEnv) {
		hostfacts.SetOverride(&hostfacts.Summary{
			Machine: map[string]any{
				"os_family":   "linux",
				"os_release":  "Fixture OS",
				"native_arch": "x86_64",
				"cpu_model":   "Fixture CPU",
				"ram_gb":      16,
				"vendor":      "GenuineFixture",
				"wsl":         false,
				"container":   false,
			},
			MachineKind:    "computer",
			HasNvidiaGPU:   false,
			NvidiaPlatform: nil,
			Locale:         "en-US",
			FullName:       "Must Be Stripped",
		})
		t.Cleanup(func() { hostfacts.SetOverride(nil) })
	})
}

func TestMachineFactsStripsFullNameAndRejectsExtra(t *testing.T) {
	hostfacts.SetOverride(&hostfacts.Summary{
		Machine:        map[string]any{"os_family": "linux"},
		MachineKind:    "computer",
		HasNvidiaGPU:   false,
		NvidiaPlatform: nil,
		Locale:         nil,
		FullName:       "Secret Name",
	})
	t.Cleanup(func() { hostfacts.SetOverride(nil) })
	b, _ := json.Marshal(HandleLine(`{"jsonrpc":"2.0","id":1,"method":"machine.facts","params":{}}`))
	var resp map[string]any
	json.Unmarshal(b, &resp)
	res := resp["result"].(map[string]any)
	if _, ok := res["full_name"]; ok {
		t.Fatalf("full_name must be stripped: %s", b)
	}
	if res["machine_kind"] != "computer" {
		t.Fatalf("%s", b)
	}
	b, _ = json.Marshal(HandleLine(`{"jsonrpc":"2.0","id":2,"method":"machine.facts","params":{"extra":1}}`))
	json.Unmarshal(b, &resp)
	errObj := resp["error"].(map[string]any)
	switch v := errObj["code"].(type) {
	case float64:
		if v != 4000 {
			t.Fatalf("%s", b)
		}
	case json.Number:
		if v.String() != "4000" {
			t.Fatalf("%s", b)
		}
	default:
		t.Fatalf("code type %T %s", errObj["code"], b)
	}
}
