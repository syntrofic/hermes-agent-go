package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteConfigKeysKeepsOtherKeysAndDropsOtherAccess(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte("# note\nplugins:\n  auto_update_check_hours: 0\nmodel: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteConfigKeys(p, KV{Key: "plugins.auto_apply", Value: true}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	want := "# note\nplugins:\n  auto_update_check_hours: 0\n  auto_apply: true\nmodel: x\n"
	if string(b) != want {
		t.Fatalf("got %q want %q", b, want)
	}
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0o640 {
		t.Fatalf("mode %o", st.Mode().Perm())
	}
	if err := WriteConfigKeys(p, KV{Key: "plugins.auto_apply", Delete: true}); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(p)
	if string(b) != "# note\nplugins:\n  auto_update_check_hours: 0\nmodel: x\n" {
		t.Fatalf("after delete %q", b)
	}
}

func TestWriteConfigKeysCreatesFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := WriteConfigKeys(p, KV{Key: "plugins.auto_apply", Value: false}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if string(b) != "plugins:\n  auto_apply: false\n" {
		t.Fatalf("got %q", b)
	}
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0o640 {
		t.Fatalf("mode %o", st.Mode().Perm())
	}
}
