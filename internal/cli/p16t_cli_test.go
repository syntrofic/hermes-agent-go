package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUninstallRequiresConfirmation(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", base)
	t.Setenv("HERMES_HOME", filepath.Join(base, ".hermes"))
	fake := filepath.Join(base, ".hermes", "config.yaml")
	if os.MkdirAll(filepath.Dir(fake), 0700) != nil || os.WriteFile(fake, []byte("_config_version: 1\n"), 0600) != nil {
		t.Fatal("write test profile")
	}
	previous := runStdin
	runStdin = strings.NewReader("")
	t.Cleanup(func() { runStdin = previous })
	for _, args := range [][]string{{"uninstall"}, {"uninstall", "--full"}, {"uninstall", "--gui"}, {"uninstall", "--data"}} {
		code, so, se := run(args...)
		if code != 1 || so != "" || !strings.Contains(se, "requires an interactive terminal") {
			t.Fatalf("%v exit %d stdout=%q stderr=%q", args, code, so, se)
		}
	}
	if rc, so, _ := run("uninstall", "--yes"); rc != 1 || !strings.Contains(so, "managed by unknown") {
		t.Fatal("an unrecognized install should be left intact")
	}
	if content, err := os.ReadFile(fake); err != nil || string(content) != "_config_version: 1\n" {
		t.Fatal("unconfirmed or unrecognized install was modified")
	}
}
