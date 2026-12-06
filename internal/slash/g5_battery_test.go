package slash

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestReadBatteryPsutilParity replays scripts/oracle_battery_sysfs.py: official
// agent.battery.read_battery + format_battery over fake power_supply trees.
func TestReadBatteryPsutilParity(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "golden", "oracle", "battery_sysfs.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name      string            `json:"name"`
		Files     map[string]string `json:"files"`
		Available bool              `json:"available"`
		Percent   *int              `json:"percent"`
		Plugged   *bool             `json:"plugged"`
		Format    string            `json:"format"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	prev := powerSupplyRoot
	defer func() { powerSupplyRoot = prev }()
	for _, c := range cases {
		root := filepath.Join(t.TempDir(), "power_supply")
		if c.Files != nil {
			_ = os.MkdirAll(root, 0o755)
			for rel, text := range c.Files {
				p := filepath.Join(root, rel)
				_ = os.MkdirAll(filepath.Dir(p), 0o755)
				if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
		powerSupplyRoot = root
		got := ReadBattery()
		eqInt := (got.Percent == nil) == (c.Percent == nil) && (got.Percent == nil || *got.Percent == *c.Percent)
		eqBool := (got.Plugged == nil) == (c.Plugged == nil) && (got.Plugged == nil || *got.Plugged == *c.Plugged)
		if got.Available != c.Available || !eqInt || !eqBool || got.Format() != c.Format {
			t.Errorf("%s: got %+v %q want available=%v percent=%v plugged=%v %q", c.Name, got, got.Format(), c.Available, c.Percent, c.Plugged, c.Format)
		}
	}
}
