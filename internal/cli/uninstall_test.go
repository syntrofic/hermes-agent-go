package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

type uninstallOracle struct {
	Files map[string]string
	Cases []struct {
		Platform, Stdout string
		Argv             []string
	}
}

func readUninstallOracle(t *testing.T) uninstallOracle {
	t.Helper()
	data, err := os.ReadFile("testdata/uninstall.json")
	var oracle uninstallOracle
	if err != nil || json.Unmarshal(data, &oracle) != nil || len(oracle.Cases) == 0 {
		t.Fatal("uninstall oracle missing")
	}
	return oracle
}

func fakeUninstallHome(t *testing.T, platform string, files map[string]string) (string, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, ".hermes")
	t.Setenv("HOME", base)
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("HERMES_RUNTIME_DIR", filepath.Join(dir, "tools"))
	t.Setenv("HERMES_SHARED_AUTH_DIR", filepath.Join(dir, "shared"))
	oldPlatform, oldBinary := uninstallPlatform, uninstallExecutable
	uninstallPlatform = platform
	uninstallExecutable = func() (string, error) { return filepath.Join(base, ".local", "bin", "hermes"), nil }
	t.Cleanup(func() { uninstallPlatform, uninstallExecutable = oldPlatform, oldBinary })
	for name, text := range files {
		if !filepath.IsLocal(name) {
			t.Fatal("invalid fixture name")
		}
		writeUninstallTestFile(t, filepath.Join(dir, name), text)
	}
	return base, dir
}

func writeUninstallTestFile(t *testing.T, name, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestUninstallDryRunMatchOfficial(t *testing.T) {
	oracle := readUninstallOracle(t)
	for _, tc := range oracle.Cases {
		t.Run(tc.Platform+"_"+strings.Join(tc.Argv, "_"), func(t *testing.T) {
			base, dir := fakeUninstallHome(t, tc.Platform, oracle.Files)
			rc, so, se := run(tc.Argv...)
			so = strings.ReplaceAll(so, base, "<HOME>")
			if rc != 0 || so != tc.Stdout || se != "" {
				t.Errorf("rc %d stdout=%q stderr=%q want %q", rc, so, se, tc.Stdout)
			}
			for name, want := range oracle.Files {
				data, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil || string(data) != want {
					t.Errorf("dry run modified %s", name)
				}
			}
		})
	}
}

func TestUninstallFakeInstallation(t *testing.T) {
	oracle := readUninstallOracle(t)
	for _, mode := range []string{"keep", "--data", "--gui", "--full"} {
		t.Run(mode, func(t *testing.T) {
			base, dir := fakeUninstallHome(t, "darwin", oracle.Files)
			other := filepath.Join(base, "unrelated", "readme")
			writeUninstallTestFile(t, other, "must survive")
			writeUninstallTestFile(t, filepath.Join(dir, "unrelated-local"), "keep")
			writeUninstallTestFile(t, filepath.Join(base, "Library", "Application Support", "Hermes", "Preferences"), "{}")
			if err := os.Symlink(filepath.Dir(other), filepath.Join(dir, "sessions", "other")); err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(base, ".local", "bin")
			if err := os.MkdirAll(bin, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(dir, "hermes-agent", "bin", "hermes"), filepath.Join(bin, "hermes")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(other, filepath.Join(bin, "node")); err != nil {
				t.Fatal(err)
			}
			args := []string{"uninstall", "--yes"}
			if mode != "keep" {
				args = append(args, mode)
			}
			rc, so, se := run(args...)
			if rc != 0 || se != "" {
				t.Fatalf("rc=%d stdout=%s stderr=%s", rc, so, se)
			}
			code := mode == "keep" || mode == "--full"
			data := mode == "--data" || mode == "--full"
			for name, want := range map[string]bool{
				"hermes-agent/hermes_cli/__init__.py":       !code,
				"hermes-agent/apps/desktop/dist/index.html": mode == "--data",
				"hermes-agent/node_modules/.fake":           !code,
				"profiles/test/config.yaml":                 true, "unrelated-local": true,
				"cache/test.txt": mode != "--full", "tools/runtime.txt": mode != "--full",
				".env": !data, "auth.json": !data, "config.yaml": !data, "sessions/demo.json": !data,
				removedDataRecord: mode == "--data",
			} {
				if uninstallExists(filepath.Join(dir, name)) != want {
					t.Errorf("unexpected state for %s, want existence=%t", name, want)
				}
			}
			if uninstallExists(filepath.Join(bin, "hermes")) == code || !uninstallExists(filepath.Join(bin, "node")) {
				t.Error("incorrect alias removal")
			}
			if uninstallExists(filepath.Join(base, "Library", "Application Support", "Hermes", "Preferences")) != (mode == "keep") {
				t.Error("unexpected GUI data state")
			}
			if b, err := os.ReadFile(other); err != nil || string(b) != "must survive" {
				t.Fatal("touched symlink target")
			}
		})
	}
}

func TestUninstallRefusesUnsafeTarget(t *testing.T) {
	oracle := readUninstallOracle(t)
	for _, kind := range []string{"home", "link", "foreign", "external-desktop", "locked", "swapped", "nested-link", "sealed"} {
		t.Run(kind, func(t *testing.T) {
			base, dir := fakeUninstallHome(t, "linux", oracle.Files)
			other := filepath.Join(base, "other")
			writeUninstallTestFile(t, filepath.Join(other, "config.yaml"), "foreign: true\n")
			writeUninstallTestFile(t, filepath.Join(other, ".env"), "leave=true\n")
			args := []string{"uninstall", "--data", "--yes"}
			switch kind {
			case "home":
				t.Setenv("HERMES_HOME", base)
			case "foreign":
				t.Setenv("HERMES_HOME", other)
			case "link":
				alias := filepath.Join(base, "home-alias")
				if err := os.Symlink(dir, alias); err != nil {
					t.Fatal(err)
				}
				t.Setenv("HERMES_HOME", alias)
			case "external-desktop":
				args = append(args, "--desktop-userdata", other)
			case "locked":
				f, err := os.Open(filepath.Join(dir, "cron", ".tick.lock"))
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
					t.Fatal(err)
				}
			case "swapped":
				layout, err := uninstallDetect()
				if err != nil {
					t.Fatal(err)
				}
				p := uninstallPlan{layout: layout}
				if err := p.dataEntries(false, false); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(filepath.Join(dir, "sessions"), filepath.Join(dir, "sessions-backup")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(other, filepath.Join(dir, "sessions")); err != nil {
					t.Fatal(err)
				}
				if err := p.apply(true); err == nil {
					t.Fatal("swapped target not refused")
				}
			case "nested-link":
				desktop := filepath.Join(dir, "hermes-agent", "apps", "desktop")
				if err := os.Rename(desktop, desktop+".bk"); err != nil {
					t.Fatal(err)
				}
				writeUninstallTestFile(t, filepath.Join(other, "dist", "secret"), "other")
				if err := os.Symlink(other, desktop); err != nil {
					t.Fatal(err)
				}
				args = []string{"uninstall", "--yes", "--gui"}
			case "sealed":
				if err := os.Rename(filepath.Join(dir, "hermes-agent", ".git"), filepath.Join(dir, "hermes-agent", "fake-git")); err != nil {
					t.Fatal(err)
				}
				writeUninstallTestFile(t, filepath.Join(dir, "hermes-agent", "install-stamp.json"), `{"distribution":"nix"}`)
				args = []string{"uninstall", "--yes", "--full"}
			}
			if kind != "swapped" {
				if rc, so, se := run(args...); rc != 1 {
					t.Fatalf("expected refusal, got %d %q %q", rc, so, se)
				}
			}
			for _, path := range []string{filepath.Join(dir, "config.yaml"), filepath.Join(dir, ".env"), filepath.Join(other, ".env"), filepath.Join(dir, "hermes-agent", "hermes_cli", "__init__.py")} {
				if !uninstallExists(path) {
					t.Fatalf("unexpected removal of %s", path)
				}
			}
		})
	}
}
