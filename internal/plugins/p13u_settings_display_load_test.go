package plugins_test

import (
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestHumanizeAndDisplayNoSecretEcho(t *testing.T) {
	label := plugins.HumanizeKey("maps_api_key")
	if label != "Maps API key" {
		t.Fatalf("%q", label)
	}
	field := map[string]any{
		"key": "maps_api_key", "label": label, "masked": true,
		"has_value": true, "value": "TESTONLY-secret-should-not-appear",
	}
	got := plugins.DisplayValue(field)
	if got != "set" {
		t.Fatalf("%q", got)
	}
	row := plugins.SettingsFieldRow(field)
	if row != "Maps API key: set" {
		t.Fatalf("%q", row)
	}
}
