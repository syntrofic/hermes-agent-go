package tuigateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/battery"
)

func noBattery(t *testing.T, env oracleTUIEnv) {
	old := battery.PowerSupplyPath
	battery.PowerSupplyPath = filepath.Join(env.Tmp, "no-power-supply") // recorded host: no battery
	battery.ClearCache()
	t.Cleanup(func() { battery.PowerSupplyPath = old; battery.ClearCache() })
}

func TestOracleTUISystem(t *testing.T) { replayOracleTUISuite(t, "tui_system", noBattery) }

// TestOracleSystemBatterySysfs replays official agent.battery over psutil's
// Linux reader on fixture sysfs trees (scripts/oracle_battery_cases.py),
// through the real system.battery dispatcher.
func TestOracleSystemBatterySysfs(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/golden/oracle/tui_system_battery_sysfs.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name   string            `json:"name"`
		Files  map[string]string `json:"files"`
		Result map[string]any    `json:"result"`
	}
	json.Unmarshal(raw, &cases)
	if len(cases) < 10 {
		t.Fatal("too few cases")
	}
	old := battery.PowerSupplyPath
	t.Cleanup(func() { battery.PowerSupplyPath = old; battery.ClearCache() })
	for _, tc := range cases {
		root := filepath.Join(t.TempDir(), "ps")
		if tc.Files != nil {
			os.MkdirAll(root, 0o755)
			for rel, text := range tc.Files {
				p := filepath.Join(root, rel)
				os.MkdirAll(filepath.Dir(p), 0o755)
				os.WriteFile(p, []byte(text), 0o644)
			}
		}
		battery.PowerSupplyPath = root
		battery.ClearCache()
		b, _ := json.Marshal(HandleLine(`{"jsonrpc":"2.0","id":1,"method":"system.battery","params":{}}`))
		var resp map[string]any
		json.Unmarshal(b, &resp)
		if !reflect.DeepEqual(resp["result"], tc.Result) {
			t.Errorf("%s: got %s want %v", tc.Name, b, tc.Result)
		}
	}
}
