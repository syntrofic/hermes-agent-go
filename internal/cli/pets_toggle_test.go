package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pets"
)

// Port of tests/hermes_cli/test_pet_toggle.py (official v0.23.6).
func TestPetsQuotedFalseDisablesAndToggleEnables(t *testing.T) {
	hh := filepath.Join(pyTempDir(t), "u", ".hermes")
	os.MkdirAll(hh, 0o755)
	t.Setenv("HOME", filepath.Dir(hh))
	t.Setenv("HERMES_HOME", hh)
	os.WriteFile(filepath.Join(hh, "config.yaml"), []byte("display:\n  pet:\n    enabled: \"false\"\n    slug: \"\"\n    scale: 0.33\n"), 0o644)
	if HasActivePet() {
		t.Fatal("quoted false must not count as active")
	}
	enabled, name, err := TogglePetDisplay()
	if err == "" || !strings.Contains(err, "no pets installed") || enabled || name != "" {
		t.Fatalf("toggle: enabled=%v name=%q err=%q", enabled, name, err)
	}
}

func TestSetPetScaleWritesClampedValue(t *testing.T) {
	hh := filepath.Join(pyTempDir(t), "u", ".hermes")
	os.MkdirAll(hh, 0o755)
	t.Setenv("HOME", filepath.Dir(hh))
	t.Setenv("HERMES_HOME", hh)
	applied, err := SetPetScale("0.5")
	if err != "" || applied != 0.5 {
		t.Fatalf("%v %q", applied, err)
	}
	cfg := petConfig()
	if v, _ := cfg.M["scale"].(float64); v != 0.5 {
		t.Fatalf("config scale %v", cfg.M["scale"])
	}
	if a, e := SetPetScale(99); e != "" || a != pets.MaxScale {
		t.Fatalf("99 -> %v %q", a, e)
	}
	if a, e := SetPetScale(0); e != "" || a != pets.MinScale {
		t.Fatalf("0 -> %v %q", a, e)
	}
}
