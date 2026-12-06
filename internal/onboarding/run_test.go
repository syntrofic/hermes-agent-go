package onboarding

import (
	"os"
	"path/filepath"
	"testing"
)

func TestShouldRunExplicitAndFresh(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "u")
	hh := filepath.Join(home, ".hermes")
	os.MkdirAll(hh, 0o755)
	t.Setenv("HOME", home)
	t.Setenv("HERMES_HOME", hh)
	if !ShouldRun(false) {
		t.Fatal("empty home should be fresh → run")
	}
	os.WriteFile(RootConfigPath(), []byte("onboarding:\n  run: false\n"), 0o644)
	if ShouldRun(false) {
		t.Fatal("explicit false")
	}
	os.WriteFile(RootConfigPath(), []byte("onboarding:\n  run: true\n"), 0o644)
	if !ShouldRun(false) {
		t.Fatal("explicit true")
	}
}
