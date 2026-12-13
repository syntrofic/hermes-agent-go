package browser

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/botdesktop"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

func writeDesktopExecutable(t *testing.T, home, body string) string {
	t.Helper()
	path := filepath.Join(home, "Google Chrome")
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("browser:\n  executable_path: "+strconv.Quote(path)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDesktopBrowserEnvironmentUsesPublishedDisplayAndSharedProfile(t *testing.T) {
	home := t.TempDir()
	childHome := t.TempDir()
	t.Setenv("TMPDIR", childHome)
	t.Setenv("DISPLAY", ":99")
	t.Setenv("XAUTHORITY", "/foreign/xauth")
	t.Setenv("XDG_CONFIG_HOME", "/foreign/config")
	values := map[string]string{
		"DISPLAY":                  ":37",
		"XAUTHORITY":               filepath.Join(home, "bot-desktop", "Xauthority"),
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=/private/bus",
		"XDG_CONFIG_HOME":          filepath.Join(home, "bot-desktop", "xdg"),
		"XDG_CACHE_HOME":           filepath.Join(home, "bot-desktop", "xdg", ".cache"),
		"XDG_DATA_HOME":            filepath.Join(home, "bot-desktop", "xdg", ".local-share"),
		"HOME":                     "/foreign/home",
	}
	profile, child, err := desktopBrowserEnvironment(home, botdesktop.Desktop{Home: home}, values)
	if err != nil {
		t.Fatal(err)
	}
	if profile != filepath.Join(home, "bot-desktop", "browser-profile") {
		t.Fatalf("profile = %q", profile)
	}
	for _, key := range []string{"DISPLAY", "XAUTHORITY", "DBUS_SESSION_BUS_ADDRESS", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME"} {
		if child[key] != values[key] {
			t.Fatalf("%s = %q, want %q", key, child[key], values[key])
		}
	}
	if child["HOME"] != "/foreign/home" {
		t.Fatal("desktop environment changed the user's HOME")
	}
	if len(child["TMPDIR"]) > 50 {
		t.Fatalf("TMPDIR is too long for Chromium sockets: %q", child["TMPDIR"])
	}
}

func TestReadLocalDevToolsFileValidation(t *testing.T) {
	profile := t.TempDir()
	path := filepath.Join(profile, "DevToolsActivePort")
	for _, invalid := range []string{
		"", "1234\n", "0\n/devtools/browser/a\n", "65536\n/devtools/browser/a\n",
		"port\n/devtools/browser/a\n", "1234\nhttp://other/browser\n", "1234\n/devtools/browser/\n",
	} {
		if err := os.WriteFile(path, []byte(invalid), 0o600); err != nil {
			t.Fatal(err)
		}
		if found, ok := readLocalDevToolsFile(profile); ok {
			t.Fatalf("accepted invalid DevTools file %q: %#v", invalid, found)
		}
	}
	if err := os.WriteFile(path, []byte("\ufeff41234\n/devtools/browser/abc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	found, ok := readLocalDevToolsFile(profile)
	if !ok || found.port != 41234 || found.path != "/devtools/browser/abc" {
		t.Fatalf("valid DevTools file = %#v, %v", found, ok)
	}
}

func TestDevToolsEndpointRequiresMatchingBrowserIdentity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"webSocketDebuggerUrl":"ws://127.0.0.1:41234/devtools/browser/abc"}`)
	}))
	defer server.Close()
	port := server.Listener.Addr().(*net.TCPAddr).Port
	ctx := context.Background()
	if !devToolsEndpointReachable(ctx, port, "/devtools/browser/abc", time.Second) {
		t.Fatal("matching endpoint was refused")
	}
	if devToolsEndpointReachable(ctx, port, "/devtools/browser/another", time.Second) {
		t.Fatal("recycled port with another browser identity was accepted")
	}
}

func TestAttachDesktopBrowserRefusesStaleSingletonOwner(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the singleton-owner probe is Linux-specific")
	}
	profile := t.TempDir()
	if err := os.WriteFile(filepath.Join(profile, "DevToolsActivePort"), []byte("41234\n/devtools/browser/abc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("host-2147483000", filepath.Join(profile, "SingletonLock")); err != nil {
		t.Fatal(err)
	}
	oldHook := localDesktopProbeHook
	oldReachable := localDevToolsReachableHook
	localDesktopProbeHook = nil
	localDevToolsReachableHook = func(context.Context, string, string, time.Duration) bool { return true }
	t.Cleanup(func() {
		localDesktopProbeHook = oldHook
		localDevToolsReachableHook = oldReachable
	})
	if _, attached, err := attachDesktopBrowser(context.Background(), t.TempDir(), profile, nil, func(string, string) {}); attached || err != nil {
		t.Fatalf("dead singleton attached: %v, %v", attached, err)
	}
}

func fakeBrowserProcess(t *testing.T, argv, env []string, output io.Writer) (*proc.Process, error) {
	t.Helper()
	script := "#!/bin/sh\ncat >/dev/null\nsleep 30\n"
	path := filepath.Join(t.TempDir(), "fake-chrome")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	// Preserve the real argv/env at the hook boundary, then run a process we
	// can wait on without a Chromium installation.
	hook := localBrowserLaunchHook
	localBrowserLaunchHook = func(ctx context.Context, _, _ []string, log io.Writer) (*proc.Process, error) {
		process, err := proc.StartWithOutput(ctx, proc.Cmd{Argv: []string{path}, Env: env, Setsid: true}, io.Discard, log)
		if err == nil {
			_, _ = output.Write([]byte(strings.Join(argv, "\x00")))
		}
		_ = hook
		return process, err
	}
	t.Cleanup(func() { localBrowserLaunchHook = hook })
	return localBrowserLaunchHook(context.Background(), argv, env, output)
}

func TestConnectDesktopBrowserAttachesExistingInstanceWithoutLaunching(t *testing.T) {
	home := t.TempDir()
	writeDesktopExecutable(t, home, "#!/bin/sh\n")
	profile := filepath.Join(home, "bot-desktop", "browser-profile")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "DevToolsActivePort"), []byte("41234\n/devtools/browser/abc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pid := os.Getpid()
	if err := os.Symlink("host-"+strconv.Itoa(pid), filepath.Join(profile, "SingletonLock")); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "linux" {
		return
	}
	oldProbe := localDesktopProbeHook
	oldReachable := localDevToolsReachableHook
	oldLaunch := localBrowserLaunchHook
	oldOwnerHook := localDesktopOwnerHook
	localDesktopProbeHook = func(string) (map[string]string, bool) {
		return map[string]string{"DISPLAY": ":37", "XAUTHORITY": filepath.Join(home, "bot-desktop", "Xauthority")}, true
	}
	localDevToolsReachableHook = func(context.Context, string, string, time.Duration) bool { return true }
	localDesktopOwnerHook = func(int, string, string) bool { return true }
	t.Cleanup(func() { localDesktopOwnerHook = oldOwnerHook })
	localBrowserLaunchHook = func(context.Context, []string, []string, io.Writer) (*proc.Process, error) {
		t.Fatal("attaching launched another browser")
		return nil, errors.New("unexpected launch")
	}
	t.Cleanup(func() {
		localDesktopProbeHook, localDevToolsReachableHook, localBrowserLaunchHook = oldProbe, oldReachable, oldLaunch
		localDesktopOwnerHook = oldOwnerHook
	})
	desktop := botdesktop.Desktop{Home: home}
	endpoint, err := connectDesktopBrowser(context.Background(), home, desktop, func(string, string) {})
	if err != nil || endpoint != "ws://127.0.0.1:41234/devtools/browser/abc" {
		t.Fatalf("attach = %q, %v", endpoint, err)
	}
}

func TestConnectDesktopBrowserLaunchesSharedProfile(t *testing.T) {
	home := t.TempDir()
	executable := writeDesktopExecutable(t, home, "#!/bin/sh\n")
	oldProbe := localDesktopProbeHook
	oldReachable := localDevToolsReachableHook
	oldLaunch := localBrowserLaunchHook
	var recordedArgv []string
	var recordedEnv []string
	output := &strings.Builder{}
	process, err := fakeBrowserProcess(t, nil, nil, output)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		process.KillTree()
		_, _ = process.Wait()
	})
	localDesktopProbeHook = func(string) (map[string]string, bool) {
		return map[string]string{"DISPLAY": ":37", "XAUTHORITY": filepath.Join(home, "bot-desktop", "Xauthority")}, true
	}
	localDevToolsReachableHook = func(context.Context, string, string, time.Duration) bool { return false }
	localBrowserLaunchHook = func(ctx context.Context, argv, env []string, stdout io.Writer) (*proc.Process, error) {
		recordedArgv = append([]string(nil), argv...)
		recordedEnv = append([]string(nil), env...)
		return process, nil
	}
	t.Cleanup(func() {
		localDesktopProbeHook, localDevToolsReachableHook, localBrowserLaunchHook = oldProbe, oldReachable, oldLaunch
	})
	desktop := botdesktop.Desktop{Home: home}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	_, err = connectDesktopBrowser(ctx, home, desktop, func(string, string) {})
	if err == nil || !strings.Contains(err.Error(), "deadline") {
		t.Fatalf("launch without a DevTools endpoint = %v", err)
	}
	if len(recordedArgv) == 0 || recordedArgv[0] != executable || !strings.Contains(strings.Join(recordedArgv, "\n"), "--user-data-dir="+filepath.Join(home, "bot-desktop", "browser-profile")) {
		t.Fatalf("shared argv = %#v", recordedArgv)
	}
	joined := strings.Join(recordedArgv, "\n")
	for _, flag := range []string{"--remote-debugging-port=0", "--test-type", "--disk-cache-size=268435456", "about:blank"} {
		if !strings.Contains(joined, flag) {
			t.Fatalf("shared launch missing %q: %#v", flag, recordedArgv)
		}
	}
	env := strings.Join(recordedEnv, "\n")
	if !strings.Contains(env, "DISPLAY=:37") || !strings.Contains(env, "XAUTHORITY="+filepath.Join(home, "bot-desktop", "Xauthority")) {
		t.Fatalf("launch env = %#v", recordedEnv)
	}
	if !reflect.DeepEqual(recordedArgv[:len(recordedArgv)-1], botdesktop.BrowserDockArgv(executable, filepath.Join(home, "bot-desktop", "browser-profile"))) {
		t.Fatal("agent argv differs from the dock argv")
	}
}

func TestSocketSafeBrowserTmpdir(t *testing.T) {
	if resolved, err := filepath.EvalSymlinks("/tmp"); err == nil {
		if got := socketSafeBrowserTmpdir("/tmp"); got != resolved {
			t.Fatalf("short TMPDIR changed: %q", got)
		}
	}
	if got := socketSafeBrowserTmpdir(strings.Repeat("x", 100)); len(got) > 50 {
		t.Fatalf("long TMPDIR was not shortened: %q", got)
	}
}
