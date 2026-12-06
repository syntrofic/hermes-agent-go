package lsp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDetectStatusManualAndMissing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", filepath.Join(dir, ".hermes"))
	t.Setenv("PATH", "/usr/bin:/bin")
	if StatusForServer("clangd") != "manual-only" {
		t.Fatalf("clangd=%s", StatusForServer("clangd"))
	}
	if StatusForServer("pyright") != "missing" {
		t.Fatalf("pyright=%s", StatusForServer("pyright"))
	}
}

func TestAlreadyInstalledViaStaging(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	hh := filepath.Join(dir, ".hermes")
	t.Setenv("HERMES_HOME", hh)
	t.Setenv("PATH", "/usr/bin:/bin")
	ResetInstallCache()
	bin := filepath.Join(BinDir(), "pyright-langserver")
	os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755)
	if StatusForServer("pyright") != "installed" {
		t.Fatal(StatusForServer("pyright"))
	}
	if WhichBinary("pyright") != bin {
		t.Fatalf("which=%q", WhichBinary("pyright"))
	}
}

func TestTryInstallViaFakeNPM(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", filepath.Join(dir, ".hermes"))
	fake := filepath.Join(dir, "npm")
	src, err := os.ReadFile(filepath.Join("..", "..", "scripts", "fixtures", "fake_npm_lsp_install.py"))
	if err != nil {
		t.Fatal(err)
	}
	// wrap: exec python script
	os.WriteFile(fake+".py", src, 0o644)
	os.WriteFile(fake, []byte("#!/bin/sh\nexec python3 \""+fake+".py\" \"$@\"\n"), 0o755)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+"/usr/bin:/bin")
	ResetInstallCache()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	path := TryInstall(ctx, "pyright")
	if path == "" || !strings.Contains(path, "pyright-langserver") {
		t.Fatalf("path=%q", path)
	}
	if StatusForServer("pyright") != "installed" {
		t.Fatal("not installed after")
	}
}

func TestFormatStatusContainsRegistry(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", filepath.Join(dir, ".hermes"))
	t.Setenv("PATH", "/usr/bin:/bin")
	out := FormatStatus(LoadServiceInfo())
	if !strings.Contains(out, "LSP Service") || !strings.Contains(out, "pyright") {
		t.Fatal(out[:200])
	}
	if !strings.Contains(out, "wait_timeout:    5.0s") {
		t.Fatalf("timeout line missing: %s", out)
	}
}
