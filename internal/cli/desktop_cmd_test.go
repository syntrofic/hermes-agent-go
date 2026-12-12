package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDesktopLauncher(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", root)
	t.Setenv("HERMES_GO_DESKTOP_ROOT", root)
	dir := filepath.Join(root, "apps", "desktop")
	makeFile := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0700); err != nil {
			t.Fatal(err)
		}
	}
	makeFile(filepath.Join(dir, "package.json"), "{}")
	for _, action := range []string{"desktop", "gui"} {
		if code, so, se := run(action, "--skip-build", "--build-only"); code != 1 || !strings.Contains(so, "no packaged desktop app") || se != "" {
			t.Fatal(code, so, se)
		}
	}
	fake := "#!/bin/sh\nprintf '%s\\n' \"$HERMES_DESKTOP_CWD\" \"$HERMES_DESKTOP_HERMES\" \"$HERMES_DESKTOP_BOOT_FAKE\" \"$HERMES_DESKTOP_DISABLE_GPU\" \"$@\"\n"
	packaged := filepath.Join(dir, "release", "linux-unpacked", "hermes")
	if runtime.GOOS == "darwin" {
		packaged = filepath.Join(dir, "release", "mac-arm64", "Hermes.app", "Contents", "MacOS", "Hermes")
	}
	makeFile(packaged, fake)
	makeFile(filepath.Join(root, "config.yaml"), "desktop:\n  disable_gpu: true\n  electron_flags: [--flag-a, --flag-b]\n")
	if code, so, se := run("desktop", "--build-only"); code != 0 || se != "" || !strings.Contains(so, "packaged app ready: "+packaged) || strings.Contains(so, "--flag-a") {
		t.Fatal(code, so, se)
	}
	exe, _ := os.Executable()
	if code, so, se := run("gui", "--cwd", root, "--local", "--close-preview", "--fake-boot", "--skip-build"); code != 0 || se != "" || !strings.HasSuffix(so, root+"\n"+exe+"\n1\n1\n--flag-a\n--flag-b\n--local\n--close-preview\n") {
		t.Fatal(code, so, se)
	}
	electron := filepath.Join(dir, "node_modules", "electron")
	makeFile(filepath.Join(electron, "package.json"), "{}")
	makeFile(filepath.Join(electron, "path.txt"), "mock-electron\n")
	makeFile(filepath.Join(electron, "dist", "mock-electron"), fake)
	makeFile(filepath.Join(dir, "dist", "index.html"), "<html></html>")
	if code, so, se := run("desktop", "--source", "--skip-build", "--local"); code != 0 || se != "" || !strings.HasSuffix(so, "\n.\n--local\n") {
		t.Fatal(code, so, se)
	}
	makeFile(filepath.Join(electron, "path.txt"), "../outside")
	if code, _, _ := run("desktop", "--source", "--skip-build"); code != 1 {
		t.Fatal(code)
	}
}
