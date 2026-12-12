package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveNonexistentPathUnderSymlink(t *testing.T) {
	env := p5env(t)
	root := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_WRITE_SAFE_ROOT", alias)
	path := filepath.Join(alias, "new", "sub", "ok.txt")
	if msg := validateWithinDir(path, root); msg != "" {
		t.Fatal(msg)
	}
	if got := asMap(t, WriteFile(map[string]any{"path": path, "content": "OK"}, env)); got["success"] != true {
		t.Fatal(got)
	}
	outside := t.TempDir()
	for _, name := range []string{"escape", "dangling"} {
		target := outside
		if name == "dangling" {
			target = filepath.Join(outside, "missing")
		}
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
		bad := filepath.Join(alias, name, "new", "file")
		if msg := validateWithinDir(bad, root); msg == "" {
			t.Fatalf("allowed %s", bad)
		}
		if got := WriteFile(map[string]any{"path": bad, "content": "bad"}, env); !strings.Contains(got, "HERMES_WRITE_SAFE_ROOT") {
			t.Fatal(got)
		}
	}
}
