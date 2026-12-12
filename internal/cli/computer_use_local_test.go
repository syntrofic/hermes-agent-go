package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const computerManifestFixture = `{"binary_version":"0.52.0","mcp_invocation":{"args":["mcp"]},"subcommands":[{"name":"mcp","args":[{"name":"--socket"},{"name":"--grant"}]},{"name":"serve","args":[{"name":"--socket"},{"name":"--permission-mode"},{"name":"--capability-manifest"},{"name":"--approve-capability-manifest"},{"name":"--embedded"}]},{"name":"stop","args":[{"name":"--socket"}]}]}`

func TestComputerUseDriverOffline(t *testing.T) {
	dir := gatewayHome(t)
	path := filepath.Join(dir, "CuaDriver.app", "Contents", "MacOS", "cua-driver")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fake"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_CUA_DRIVER_CMD", path)
	t.Setenv("OPENAI_API_KEY", "TESTONLY_keep_out")
	if strings.Contains(strings.Join(cuaEnv(), " "), "TESTONLY_keep_out") {
		t.Fatal("credentials inherited by driver")
	}
	oldPlatform, oldRun, oldReport := cuaPlatform, cuaRun, cuaHealthReport
	t.Cleanup(func() { cuaPlatform, cuaRun, cuaHealthReport = oldPlatform, oldRun, oldReport })
	cuaPlatform = "darwin"
	var granted, signed, registered bool
	cuaRun = func(_ time.Duration, prog string, args ...string) (string, int) {
		switch {
		case prog == "/usr/bin/codesign":
			signed = true
			return "Identifier=com.trycua.driver\nTeamIdentifier=4YEC26S9KF\n", 0
		case strings.HasSuffix(prog, "/lsregister"):
			if !signed {
				t.Fatal("bundle registered without signature validation")
			}
			registered = true
			return "", 0
		case prog != path:
			t.Fatal("unexpected helper")
		}
		switch strings.Join(args, " ") {
		case "manifest":
			return computerManifestFixture, 0
		case "--version":
			return "0.52.0", 0
		case "doctor --json":
			return `{"ok":true,"probes":[{"label":"driver","status":"ok","message":"running"}]}`, 0
		case "permissions status --json":
			return fmt.Sprintf(`{"screen_recording":%t,"accessibility":true,"screen_recording_capturable":true}`, granted), 0
		case "permissions grant":
			granted = true
			return "requested", 0
		}
		t.Fatal("unexpected driver invocation")
		return "", 1
	}
	cuaHealthReport = func(bin string, filters map[string]any) map[string]any {
		if bin != path || !slices.Equal(filters["include"].([]string), []string{"display"}) || !slices.Equal(filters["skip"].([]string), []string{"other"}) {
			t.Fatal("filter mismatch")
		}
		return map[string]any{"schema_version": 1, "driver_version": "0.52.0", "overall": "ok", "platform": "darwin", "checks": []any{}}
	}
	for _, tc := range []struct {
		args string
		code int
		want string
	}{
		{"status", 0, "externally managed"},
		{"install --upgrade", 0, "ready"},
		{"permissions status", 1, "Grant: hermes computer-use permissions grant"},
		{"permissions grant", 0, "Requesting Accessibility"},
		{"permissions status --json", 0, `"ready": true`},
		{"doctor --include display --skip other --json", 0, `"version_mismatch": false`},
	} {
		rc, out, e := run(append([]string{"computer-use"}, strings.Fields(tc.args)...)...)
		if rc != tc.code || !strings.Contains(out, tc.want) || strings.Contains(out+e, "TESTONLY") {
			t.Fatalf("%s unexpected code %d %q", tc.args, rc, out)
		}
	}
	if !registered || !granted {
		t.Fatal("expected explicit actions were skipped")
	}
}

func TestComputerUseInstallChecksumAndPaths(t *testing.T) {
	home := gatewayHome(t)
	oldPlatform, oldRun, oldFetch := cuaPlatform, cuaRun, cuaFetch
	t.Cleanup(func() { cuaPlatform, cuaRun, cuaFetch = oldPlatform, oldRun, oldFetch })
	cuaPlatform = "linux"
	probes := 0
	cuaRun = func(_ time.Duration, _ string, _ ...string) (string, int) {
		probes++
		return computerManifestFixture, 0
	}
	for _, name := range []string{"../outside", "/absolute", "cua-driver"} {
		var buf bytes.Buffer
		compress := gzip.NewWriter(&buf)
		writer := tar.NewWriter(compress)
		if err := writer.WriteHeader(&tar.Header{Name: name, Mode: 0700, Size: 4}); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte("fake")); err != nil {
			t.Fatal(err)
		}
		_ = writer.Close()
		_ = compress.Close()
		pin := sha256.Sum256(buf.Bytes())
		cuaFetch = func(_ string, dst io.Writer) error { _, err := dst.Write(buf.Bytes()); return err }
		dest := filepath.Join(home, "stage")
		if err := installCUAArtifact(cuaArtifact{URL: "unused", SHA256: "wrong"}, dest); err == nil || probes != 0 {
			t.Fatal("accepted checksum mismatch")
		}
		err := installCUAArtifact(cuaArtifact{URL: "unused", SHA256: hex.EncodeToString(pin[:])}, dest)
		if name != "cua-driver" && (err == nil || probes != 0) {
			t.Fatal("unsafe archive unpacked")
		}
		if name == "cua-driver" && (err != nil || probes != 1) {
			t.Fatalf("valid staged archive rejected: %v", err)
		}
	}
}

func TestComputerUseScreenOffline(t *testing.T) {
	root := gatewayHome(t)
	oldPlatform, oldLookup, oldInstall := cuaPlatform, screenLookup, screenRunInstall
	oldStart, oldStop, oldOwner := screenStart, screenStop, screenOwner
	t.Cleanup(func() {
		cuaPlatform, screenLookup, screenRunInstall = oldPlatform, oldLookup, oldInstall
		screenStart, screenStop, screenOwner = oldStart, oldStop, oldOwner
	})
	cuaPlatform = "linux"
	var installed, running bool
	screenLookup = func(bin string) (string, error) {
		if !installed && bin == "Xvnc" {
			return "", errors.New("not installed")
		}
		return "/fake/" + bin, nil
	}
	screenRunInstall = func(c *Ctx, args []string) int {
		if !slices.Contains(args, "apt-get") || !slices.Contains(args, "tigervnc-standalone-server") {
			t.Fatal("wrong package plan")
		}
		installed = true
		return 0
	}
	screenOwner = func(dir string) (int, string) {
		if running {
			return 555, ":90"
		}
		return 0, ""
	}
	screenStart = func(dir, profile, geometry string) (string, error) {
		if !installed || dir != filepath.Join(root, "bot-desktop") || geometry != "1440x900" {
			t.Fatal("unexpected launch")
		}
		running = true
		return ":90", nil
	}
	screenStop = func(dir string) (bool, error) { running = false; return true, nil }
	for _, tc := range []struct {
		args string
		code int
		want string
	}{
		{"status", 1, "packages missing"},
		{"install --yes", 0, "ready"},
		{"start", 0, "DISPLAY :90"},
		{"status", 0, "pid 555"},
	} {
		rc, out, e := run(append([]string{"computer-use", "screen"}, strings.Fields(tc.args)...)...)
		if rc != tc.code || !strings.Contains(out+e, tc.want) {
			t.Fatalf("%s unexpected result %d %s", tc.args, rc, out+e)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "bot-desktop", "lease.json"), []byte(`{"holder":"human","viewer_id":"TESTONLY_private","epoch":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	if rc, out, e := run("computer-use", "screen", "status", "--json"); rc != 0 || strings.Contains(out+e, "TESTONLY") || !strings.Contains(out, `"viewer_id": null`) {
		t.Fatal("private viewer id leaked")
	}
	if rc, _, _ := run("computer-use", "screen", "stop"); rc != 1 || !running {
		t.Fatal("interrupted human viewer")
	}
	if rc, _, _ := run("computer-use", "screen", "stop", "--force"); rc != 0 || running {
		t.Fatal("explicit stop failed")
	}
}

func TestBrowserCloseProfileMock(t *testing.T) {
	gatewayHome(t)
	oldDetect, oldClose := browserDefault, browserCloseOwner
	t.Cleanup(func() { browserDefault, browserCloseOwner = oldDetect, oldClose })
	browserDefault = func() string { return "" }
	calls := 0
	browserCloseOwner = func(dir string, b browserKind) (bool, string) {
		calls++
		if !strings.HasPrefix(dir, os.Getenv("HOME")) || b.macID != "com.google.chrome" {
			t.Fatal("unexpected target")
		}
		return true, "closed the browser and the profile lock released."
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	if rc, _, _ := run("browser", "close-profile"); rc != 1 || calls != 0 {
		t.Fatal("no default must not select a browser")
	}
	if rc, _, _ := run("browser", "close-profile", "--browser", "chrome"); rc != 0 || calls != 1 {
		t.Fatal("explicit close did not run once")
	}
}
