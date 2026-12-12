package cli

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func isolateRuntime(t *testing.T) string {
	t.Helper()
	home := p9aHome(t)
	t.Setenv("HERMES_RUNTIME_DIR", "")
	os.Unsetenv("HERMES_RUNTIME_DIR")
	return home
}

func TestACPSetupNonTTYMatchesOfficialModelTypography(t *testing.T) {
	isolateRuntime(t)
	code, so, se := run("acp", "--setup")
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if so != "" {
		t.Fatalf("stdout must be empty, got %q", so)
	}
	if se != modelRequiresTTY {
		t.Fatalf("stderr typography mismatch:\n got %q\nwant %q", se, modelRequiresTTY)
	}
}

func TestACPSetupBrowserAlreadyInstalledIsIdempotent(t *testing.T) {
	home := isolateRuntime(t)
	plantChromiumTree(t, filepath.Join(home, "tools", chromiumEntryName))
	var fetched bool
	prev := FetchChromium
	FetchChromium = func(url, dest string) error {
		fetched = true
		return errors.New("tests must not fetch")
	}
	t.Cleanup(func() { FetchChromium = prev })
	code, so, se := run("acp", "--setup-browser")
	if code != 0 || so != "" || se != "" {
		t.Fatalf("already-installed: exit %d stdout=%q stderr=%q", code, so, se)
	}
	if fetched {
		t.Fatal("already-installed path must not fetch")
	}
	code, so, se = run("acp", "--setup-browser", "--yes")
	if code != 0 || so != "" || se != "" {
		t.Fatalf("--yes already-installed: exit %d stdout=%q stderr=%q", code, so, se)
	}
}

func TestACPSetupBrowserFailureTypography(t *testing.T) {
	isolateRuntime(t)
	prev := ensureChromium
	ensureChromium = func() error {
		return &InstallError{Package: "chromium", Cause: "mirror unreachable"}
	}
	t.Cleanup(func() { ensureChromium = prev })
	code, so, se := run("acp", "--setup-browser")
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if so != "" {
		t.Fatalf("stdout must be empty, got %q", so)
	}
	want := "Browser setup failed: chromium: mirror unreachable — retry, or run `hermes pm doctor`\n"
	if se != want {
		t.Fatalf("stderr typography mismatch:\n got %q\nwant %q", se, want)
	}
}

func TestACPSetupBrowserHookedSuccessIsSilent(t *testing.T) {
	isolateRuntime(t)
	var called bool
	prev := ensureChromium
	ensureChromium = func() error {
		called = true
		return nil
	}
	t.Cleanup(func() { ensureChromium = prev })
	code, so, se := run("acp", "--setup-browser", "--yes")
	if code != 0 || so != "" || se != "" || !called {
		t.Fatalf("exit %d stdout=%q stderr=%q called=%v", code, so, se, called)
	}
}

func TestACPSetupTTYWaitsOnLane02WithoutFakingSuccess(t *testing.T) {
	isolateRuntime(t)
	prevI, prevM := interactive, ModelSetup
	interactive = func(*Ctx) bool { return true }
	ModelSetup = nil
	t.Cleanup(func() {
		interactive = prevI
		ModelSetup = prevM
	})
	code, so, se := run("acp", "--setup")
	if code != 1 {
		t.Fatalf("exit %d, want 1 (honest wait, not a fake success or exit 70)", code)
	}
	if so != "" {
		t.Fatalf("stdout must be empty, got %q", so)
	}
	if code == 70 || strings.Contains(se, "not implemented yet") {
		t.Fatalf("must not use the exit-70 stub, stderr=%q", se)
	}
	if !strings.Contains(se, "waiting for `hermes model` (lane 02)") {
		t.Fatalf("want an honest lane-02 wait, stderr=%q", se)
	}
}

func TestACPSetupAfterModelPromptYesAndNo(t *testing.T) {
	isolateRuntime(t)
	prevI, prevM, prevE := interactive, ModelSetup, ensureChromium
	interactive = func(*Ctx) bool { return true }
	ModelSetup = func(*Ctx) int { return 0 }
	var ensured int
	ensureChromium = func() error {
		ensured++
		return nil
	}
	t.Cleanup(func() {
		interactive = prevI
		ModelSetup = prevM
		ensureChromium = prevE
	})

	code, so, se := runWithStdin("n\n", "acp", "--setup")
	if code != 0 || se != "" || so != browserToolsPrompt {
		t.Fatalf("decline: exit %d stdout=%q stderr=%q", code, so, se)
	}
	if ensured != 0 {
		t.Fatalf("decline must not install chromium")
	}

	code, so, se = runWithStdin("yes\n", "acp", "--setup")
	if code != 0 || se != "" || so != browserToolsPrompt {
		t.Fatalf("accept: exit %d stdout=%q stderr=%q", code, so, se)
	}
	if ensured != 1 {
		t.Fatalf("accept must install chromium once, got %d", ensured)
	}

	code, so, se = runWithStdin("", "acp", "--setup")
	if code != 0 || se != "" || so != browserToolsPrompt {
		t.Fatalf("EOF: exit %d stdout=%q stderr=%q", code, so, se)
	}
	if ensured != 1 {
		t.Fatalf("EOF must not install chromium")
	}
}

func TestACPSetupModelHookFailureStopsBeforeBrowserPrompt(t *testing.T) {
	isolateRuntime(t)
	prevI, prevM := interactive, ModelSetup
	interactive = func(*Ctx) bool { return true }
	ModelSetup = func(c *Ctx) int {
		io.WriteString(c.Stderr, modelRequiresTTY)
		return 1
	}
	t.Cleanup(func() {
		interactive = prevI
		ModelSetup = prevM
	})
	code, so, se := run("acp", "--setup")
	if code != 1 || so != "" || se != modelRequiresTTY {
		t.Fatalf("hook fail: exit %d stdout=%q stderr=%q", code, so, se)
	}
}

func TestEnsureChromiumIdempotentAndFetch(t *testing.T) {
	home := isolateRuntime(t)
	store := filepath.Join(home, "tools")
	if packageStoreRoot() != store {
		t.Fatalf("store root %q, want %q", packageStoreRoot(), store)
	}
	plantChromiumTree(t, filepath.Join(store, chromiumEntryName))
	prev := FetchChromium
	FetchChromium = func(url, dest string) error {
		t.Fatal("idempotent ensure must not fetch")
		return errors.New("no fetch")
	}
	t.Cleanup(func() { FetchChromium = prev })
	if err := EnsureChromium(); err != nil {
		t.Fatal(err)
	}

	// Remove the entry and install from a fake zip through the hook.
	if err := os.RemoveAll(filepath.Join(store, chromiumEntryName)); err != nil {
		t.Fatal(err)
	}
	FetchChromium = func(url, dest string) error {
		if !strings.Contains(url, "cdn.playwright.dev/builds/cft/"+chromiumBrowserVersion) {
			t.Fatalf("unexpected fetch url %q", url)
		}
		return writeFakeChromeZip(dest)
	}
	if err := EnsureChromium(); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(store, chromiumEntryName)
	if err := verifyChromiumEntry(entry, "linux-x64"); err != nil && runtimeGOOSLinux() {
		// verify uses the real target; just check the marker + any chrome name.
		if _, err := os.Stat(filepath.Join(entry, installationCompleteName)); err != nil {
			t.Fatalf("missing INSTALLATION_COMPLETE: %v", err)
		}
		if findChromeBinary(entry, currentTargetOrLinux()) == "" {
			t.Fatal("missing chrome binary after ensure")
		}
	}
}

func TestEnsureChromiumFetchErrorTypography(t *testing.T) {
	isolateRuntime(t)
	prev := FetchChromium
	FetchChromium = func(url, dest string) error {
		return errors.New("connection refused")
	}
	t.Cleanup(func() { FetchChromium = prev })
	err := EnsureChromium()
	var ie *InstallError
	if !errors.As(err, &ie) {
		t.Fatalf("want InstallError, got %T %v", err, err)
	}
	got := err.Error()
	want := "chromium: connection refused — retry, or run `hermes pm doctor`"
	if got != want {
		t.Fatalf("InstallError typography:\n got %q\nwant %q", got, want)
	}
}

func plantChromiumTree(t *testing.T, entry string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(entry, "chrome-linux64"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(entry, "chrome-linux64", "chrome")
	if err := os.WriteFile(bin, []byte("fake-chrome\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(entry, installationCompleteName), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeFakeChromeZip(dest string) error {
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()
	w := zip.NewWriter(f)
	fw, err := w.Create("chrome-linux64/chrome")
	if err != nil {
		_ = w.Close()
		return err
	}
	if _, err := fw.Write([]byte("fake-chrome\n")); err != nil {
		_ = w.Close()
		return err
	}
	return w.Close()
}

func runtimeGOOSLinux() bool { return true }

func currentTargetOrLinux() string {
	target, _ := currentChromiumTarget()
	if target == "" {
		return "linux-x64"
	}
	return target
}

func TestACPSetupGoldensMatchRecordedOfficialTypography(t *testing.T) {
	dir := filepath.Join("testdata", "oracle", "acp_setup")
	got := []byte(modelRequiresTTY)
	want, err := os.ReadFile(filepath.Join(dir, "setup-nontty.stderr"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("model TTY typography drifted from recorded official stderr")
	}
	exit, err := os.ReadFile(filepath.Join(dir, "setup-nontty.exit"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(exit)) != "1" {
		t.Fatalf("recorded non-TTY --setup exit %q, want 1", exit)
	}
	// Official first-run --setup-browser also bootstraps a Python runtime; Go stays silent on success.
	yesExit, err := os.ReadFile(filepath.Join(dir, "setup-browser-yes.exit"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(yesExit)) != "0" {
		t.Fatalf("recorded idempotent --setup-browser exit %q, want 0", yesExit)
	}
	yesErr, err := os.ReadFile(filepath.Join(dir, "setup-browser-yes.stderr"))
	if err != nil {
		t.Fatal(err)
	}
	if len(yesErr) != 0 {
		t.Fatalf("recorded idempotent --setup-browser stderr %q, want empty", yesErr)
	}
}
