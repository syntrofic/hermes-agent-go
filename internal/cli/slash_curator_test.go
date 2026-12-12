package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCuratorSlashRoutes(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HERMES_HOME", h)
	t.Setenv("HOME", h)
	t.Setenv("HERMES_BUNDLED_SKILLS", filepath.Join(h, "no-bundles"))
	for _, cmd := range []string{"status", "pause", "status", "resume", "list-archived", "list-unmanaged"} {
		rc, want, err := run("curator", cmd)
		if rc != 0 || err != "" || want == "" {
			t.Fatal(cmd, rc, want, err)
		}
		raw := "/curator " + cmd
		if cmd == "status" {
			raw = "/curator"
		}
		if rc, got, e := run("-z", raw); rc != 0 || e != "" || got != want {
			t.Fatalf("%s: %d %q %q want %q", raw, rc, got, e, want)
		}
	}
	if rc, out, e := run("-z", "/curator --help"); rc != 0 || e != "" || !strings.Contains(out, "usage:") {
		t.Fatal(rc, out, e)
	}
}
