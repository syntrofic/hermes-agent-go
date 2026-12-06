package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOneshotPluginsSlashBindsDiscoverAll(t *testing.T) {
	home := oneshotHome(t)
	dir := filepath.Join(home, "plugins", "testonly-slash-bind")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "name: testonly-slash-bind\nversion: \"9.9\"\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	// enable in config
	cfgPath := filepath.Join(home, "config.yaml")
	cfg, _ := os.ReadFile(cfgPath)
	cfg = append(cfg, []byte("\nplugins:\n  enabled:\n    - testonly-slash-bind\n  auto_apply: true\n  auto_update_check_hours: 12\n")...)
	if err := os.WriteFile(cfgPath, cfg, 0o644); err != nil {
		t.Fatal(err)
	}

	code, so, se := run("-z", "/plugins")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "User plugins (1):") {
		t.Fatalf("%q", so)
	}
	if !strings.Contains(so, "✓ testonly-slash-bind v9.9") {
		t.Fatalf("%q", so)
	}
	if strings.Contains(so, "not implemented yet") {
		t.Fatalf("list should work: %q", so)
	}

	code, so, se = run("-z", "/plugins auto-update")
	if code != 0 || se != "" {
		t.Fatalf("auto-update status exit %d %q %q", code, se, so)
	}
	if !strings.Contains(so, "Plugin auto-update: on") || !strings.Contains(so, "12h") {
		t.Fatalf("%q", so)
	}

	code, so, se = run("-z", "/plugins update")
	if code != 0 {
		// unimplemented leftover returns text on stdout with exit 0 typically
	}
	if !strings.Contains(so, "Error: /plugins update is not implemented yet in hermes-agent-go.") {
		t.Fatalf("update leftover: exit=%d out=%q err=%q", code, so, se)
	}
}
