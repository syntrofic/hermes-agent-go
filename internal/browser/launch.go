package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/botdesktop"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/httpx"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

type browserCandidate struct {
	name string
	path string
}

var localBrowserLaunchHook func(context.Context, []string, []string, io.Writer) (*proc.Process, error)

var localDesktopProbeHook func(string) (map[string]string, bool)
var localDevToolsReachableHook func(context.Context, string, string, time.Duration) bool
var localDesktopOwnerHook func(int, string, string) bool

// Reachable checks a CDP endpoint. Discovery URLs use /json/version and /json.
// Concrete browser WebSockets check TCP reachability without consuming a second
// browser-level connection.
func Reachable(ctx context.Context, rawURL string, timeout time.Duration) bool {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return false
	}
	if !strings.Contains(rawURL, "://") {
		rawURL = "http://" + rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return false
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" || u.Scheme == "wss" {
			port = "443"
		} else {
			port = "80"
		}
	}
	if (u.Scheme == "ws" || u.Scheme == "wss") && strings.HasPrefix(u.Path, "/devtools/browser/") {
		dialer := net.Dialer{Timeout: timeout}
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}
	scheme := u.Scheme
	if scheme == "ws" {
		scheme = "http"
	} else if scheme == "wss" {
		scheme = "https"
	}
	if scheme != "http" && scheme != "https" {
		return false
	}
	u.Scheme = scheme
	u.Path, u.RawPath, u.RawQuery, u.Fragment = "", "", "", ""
	client, err := httpx.New(httpx.Options{Timeout: timeout, ConnectTimeout: timeout, NoProxyEnv: true, RedactURL: RedactURL})
	if err != nil {
		return false
	}
	for _, path := range []string{"/json/version", "/json"} {
		probe := *u
		probe.Path = path
		req, err := client.NewRequest(ctx, http.MethodGet, probe.String(), nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return true
		}
	}
	return false
}

func DiscoverLocal(ctx context.Context, port int, timeout time.Duration) string {
	for _, host := range []string{"127.0.0.1", "[::1]"} {
		candidate := "http://" + net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(port))
		if Reachable(ctx, candidate, timeout) {
			return candidate
		}
	}
	return ""
}

func tcpOpen(host string, port int, timeout time.Duration) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), timeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func freeDebugPort(preferred int) int {
	for port := preferred + 1; port <= preferred+10; port++ {
		ok := true
		for _, host := range []string{"127.0.0.1", "::1"} {
			listener, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
			if err != nil {
				ok = false
				break
			}
			_ = listener.Close()
		}
		if ok {
			return port
		}
	}
	return preferred + 1
}

func configuredExecutable(home string) string {
	cfg, err := config.Load(filepath.Join(home, "config.yaml"))
	if err != nil {
		return ""
	}
	value, _ := config.GetNested(cfg, []string{"browser", "executable_path"})
	path, _ := value.(string)
	path = strings.TrimSpace(path)
	if path == "~" || strings.HasPrefix(path, "~/") {
		if userHome, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(userHome, strings.TrimPrefix(path, "~"))
		}
	}
	return path
}

func debugCandidates() []browserCandidate {
	var out []browserCandidate
	seen := map[string]bool{}
	add := func(name, path string) {
		if path == "" || seen[path] {
			return
		}
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			seen[path] = true
			out = append(out, browserCandidate{name, path})
		}
	}
	switch runtime.GOOS {
	case "darwin":
		for _, candidate := range []browserCandidate{
			{"chrome", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"},
			{"chromium", "/Applications/Chromium.app/Contents/MacOS/Chromium"},
			{"brave", "/Applications/Brave Browser.app/Contents/MacOS/Brave Browser"},
			{"brave-origin", "/Applications/Brave Origin.app/Contents/MacOS/Brave Origin"},
			{"edge", "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge"},
		} {
			add(candidate.name, candidate.path)
		}
	case "windows":
		for _, name := range []string{"chrome", "chromium", "brave", "brave-origin", "msedge"} {
			if path, err := exec.LookPath(name + ".exe"); err == nil {
				add(name, path)
			}
		}
	default:
		for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "brave-browser", "brave-browser-stable", "brave", "brave-origin", "microsoft-edge", "microsoft-edge-stable", "msedge"} {
			if path, err := exec.LookPath(name); err == nil {
				add(name, path)
			}
		}
		for _, path := range []string{"/opt/google/chrome/chrome", "/usr/bin/google-chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser", "/snap/bin/brave", "/opt/brave.com/brave/brave-browser", "/usr/bin/microsoft-edge"} {
			add(filepath.Base(path), path)
		}
	}
	return out
}

// ConnectLocal attaches to the profile's shared Bot Desktop Chromium while its
// verified screen is published. Otherwise it discovers or launches a private
// debug browser. Either launched browser outlives this call.
func ConnectLocal(ctx context.Context, home string, announce func(string, string)) (string, error) {
	home = ProfileKey(home)
	if desktop := botdesktop.New(home); desktop.PublishedDisplay() != "" {
		if endpoint, err := connectDesktopBrowser(ctx, home, desktop, announce); err == nil {
			return endpoint, nil
		} else {
			announce(err.Error(), "error")
			return "", err
		}
	}
	if discovered := DiscoverLocal(ctx, 9222, time.Second); discovered != "" {
		announce("Chromium-family browser is already listening at "+discovered, "info")
		return discovered, nil
	}
	port := 9222
	if tcpOpen("127.0.0.1", port, 300*time.Millisecond) || tcpOpen("::1", port, 300*time.Millisecond) {
		port = freeDebugPort(port)
		announce(fmt.Sprintf("Port 9222 is occupied by another application that isn't a CDP browser — launching a debug browser on port %d instead...", port), "info")
	} else {
		announce("Chromium-family browser isn't running with remote debugging — attempting to launch...", "info")
	}
	candidates := debugCandidates()
	if override := configuredExecutable(home); override != "" {
		candidates = append([]browserCandidate{{"configured", override}}, candidates...)
	}
	if len(candidates) == 0 {
		return "", errors.New("No supported Chromium-family browser executable was found. Install one or start a Chromium-family browser with --remote-debugging-port=9222, then retry /browser connect")
	}
	profile := filepath.Join(home, "chrome-debug")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		return "", fmt.Errorf("could not create browser debug profile: %w", err)
	}
	_ = os.Chmod(profile, 0o700)
	for _, candidate := range candidates {
		logPath := filepath.Join(profile, "launch-stderr.log")
		log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			continue
		}
		_ = os.Chmod(logPath, 0o600)
		argv := []string{candidate.path, fmt.Sprintf("--remote-debugging-port=%d", port), "--user-data-dir=" + profile, "--no-first-run", "--no-default-browser-check"}
		env := proc.HermesSubprocessEnv(nil, false)
		env["HERMES_HOME"] = home
		var process *proc.Process
		if localBrowserLaunchHook != nil {
			process, err = localBrowserLaunchHook(ctx, argv, proc.EnvList(env), log)
		} else {
			process, err = proc.StartWithOutput(ctx, proc.Cmd{Argv: argv, Env: proc.EnvList(env), Setsid: true}, io.Discard, log)
		}
		if err == nil {
			go func() {
				_, _ = process.Wait()
				_ = log.Close()
			}()
		} else {
			_ = log.Close()
			continue
		}
		for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
			if discovered := DiscoverLocal(ctx, port, 150*time.Millisecond); discovered != "" {
				announce("Chromium-family browser launched and listening on port "+strconv.Itoa(port), "info")
				return discovered, nil
			}
			select {
			case <-process.Exited():
				err = errors.New("browser exited")
			case <-ctx.Done():
				err = ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
			if err != nil {
				break
			}
		}
		if err == nil {
			announce("Chromium-family browser launched and listening on port "+strconv.Itoa(port), "info")
			return "http://127.0.0.1:" + strconv.Itoa(port), nil
		}
		if tail, readErr := os.ReadFile(logPath); readErr == nil && len(tail) > 0 {
			lines := strings.Split(strings.TrimSpace(string(tail)), "\n")
			announce(filepath.Base(candidate.path)+" exited before the debug port opened: "+lines[len(lines)-1], "error")
		}
	}
	return "", errors.New("Browser not connected — start a Chromium-family browser with remote debugging and retry /browser connect")
}

func desktopBrowserEnvironment(home string, desktop botdesktop.Desktop, values map[string]string) (string, map[string]string, error) {
	if localDesktopProbeHook != nil {
		probed, ok := localDesktopProbeHook(home)
		if ok {
			values = probed
		}
	}
	if strings.TrimSpace(values["DISPLAY"]) == "" {
		return "", nil, errors.New("the shared Bot Desktop browser has no verified DISPLAY")
	}
	child := proc.HermesSubprocessEnv(nil, false)
	for _, key := range []string{"DISPLAY", "XAUTHORITY", "DBUS_SESSION_BUS_ADDRESS", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME"} {
		delete(child, key)
	}
	for key, value := range values {
		if value != "" {
			child[key] = value
		}
	}
	child["HERMES_HOME"] = home
	child["XDG_SESSION_TYPE"] = "x11"
	child["XDG_CURRENT_DESKTOP"] = "XFCE"
	child["GDK_BACKEND"] = "x11"
	child["QT_QPA_PLATFORM"] = "xcb"
	child["TMPDIR"] = socketSafeBrowserTmpdir(child["TMPDIR"])
	return botdesktop.BrowserProfileDir(home), child, nil
}

func socketSafeBrowserTmpdir(candidate string) string {
	if candidate == "" {
		candidate = "/tmp"
	}
	if resolved, err := filepath.EvalSymlinks(candidate); err == nil {
		candidate = resolved
	}
	if len(candidate) <= 50 {
		return candidate
	}
	if resolved, err := filepath.EvalSymlinks("/tmp"); err == nil {
		return resolved
	}
	return "/tmp"
}

type localDevToolsFile struct {
	port int
	path string
}

func readLocalDevToolsFile(profile string) (localDevToolsFile, bool) {
	raw, err := os.ReadFile(filepath.Join(profile, "DevToolsActivePort"))
	if err != nil {
		return localDevToolsFile{}, false
	}
	lines := strings.Split(strings.TrimPrefix(strings.TrimSpace(string(raw)), "\ufeff"), "\n")
	if len(lines) < 2 {
		return localDevToolsFile{}, false
	}
	port, err := strconv.Atoi(strings.TrimSpace(lines[0]))
	if err != nil || port < 1 || port > 65535 || !strings.HasPrefix(lines[1], "/devtools/browser/") || len(lines[1]) < len("/devtools/browser/")+1 {
		return localDevToolsFile{}, false
	}
	return localDevToolsFile{port: port, path: lines[1]}, true
}

func devToolsEndpointReachable(ctx context.Context, port int, path string, timeout time.Duration) bool {
	if localDevToolsReachableHook != nil {
		return localDevToolsReachableHook(ctx, "http://127.0.0.1:"+strconv.Itoa(port), path, timeout)
	}
	endpoint := "http://127.0.0.1:" + strconv.Itoa(port)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/json/version", nil)
	if err != nil {
		return false
	}
	client := &http.Client{Timeout: timeout, Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var body struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body) != nil {
		return false
	}
	return strings.HasSuffix(body.WebSocketDebuggerURL, path)
}

func attachDesktopBrowser(ctx context.Context, home, profile string, values map[string]string, announce func(string, string)) (string, bool, error) {
	found, ok := readLocalDevToolsFile(profile)
	if !ok || !devToolsEndpointReachable(ctx, found.port, found.path, 250*time.Millisecond) {
		return "", false, nil
	}
	if runtime.GOOS == "linux" {
		// The file can outlive Chromium. A live owner of this exact profile
		// is required before a stale file may redirect the agent.
		owner, err := os.Readlink(filepath.Join(profile, "SingletonLock"))
		if err != nil {
			return "", false, nil
		}
		_, rawPID, _ := strings.Cut(owner, "-")
		pid, err := strconv.Atoi(rawPID)
		if err != nil || !desktopProfileOwner(pid, home, profile) {
			return "", false, nil
		}
	}
	announce("Attached the agent browser to the Bot Desktop's already-running Chromium.", "info")
	return "ws://127.0.0.1:" + strconv.Itoa(found.port) + found.path, true, nil
}

func desktopProfileOwner(pid int, home, profile string) bool {
	if localDesktopOwnerHook != nil {
		return localDesktopOwnerHook(pid, home, profile)
	}
	return localDesktopProcess(pid, home, profile)
}

func localDesktopProcess(pid int, home, profile string) bool {
	if pid <= 1 {
		return false
	}
	if err := syscall.Kill(pid, 0); err != nil {
		return false
	}
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return false
	}
	return strings.Contains(string(raw), "--user-data-dir="+profile) || strings.Contains(string(raw), "--user-data-dir="+filepath.Join(home, "chrome-debug"))
}

func connectDesktopBrowser(ctx context.Context, home string, desktop botdesktop.Desktop, announce func(string, string)) (string, error) {
	values := desktop.PublishedEnv()
	profile, child, err := desktopBrowserEnvironment(home, desktop, values)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(profile, 0o700); err != nil {
		return "", fmt.Errorf("could not create the shared browser profile: %w", err)
	}
	_ = os.Chmod(profile, 0o700)
	if endpoint, attached, _ := attachDesktopBrowser(ctx, home, profile, values, announce); attached {
		return endpoint, nil
	}
	executable := botdesktop.BrowserExecutable(home)
	if executable == "" {
		return "", errors.New("No supported Chromium-family browser executable was found for the Bot Desktop browser.")
	}
	argv := botdesktop.BrowserDockArgv(executable, profile)
	argv = append(argv, "about:blank")
	logPath := filepath.Join(profile, "launch-stderr.log")
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	defer log.Close()
	process, err := launchDesktopProcess(ctx, argv, proc.EnvList(child), log)
	if err != nil {
		return "", fmt.Errorf("could not launch the Bot Desktop browser: %w", err)
	}
	go func() { _, _ = process.Wait() }()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		if found, ok := readLocalDevToolsFile(profile); ok && devToolsEndpointReachable(ctx, found.port, found.path, 200*time.Millisecond) {
			announce("Launched the Bot Desktop's shared Chromium browser.", "info")
			return "ws://127.0.0.1:" + strconv.Itoa(found.port) + found.path, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-process.Exited():
			return "", errors.New("the Bot Desktop browser exited before exposing its DevTools endpoint")
		case <-deadline.C:
			return "", errors.New("the Bot Desktop browser did not expose its DevTools endpoint within 5 seconds")
		case <-tick.C:
		}
	}
}

func launchDesktopProcess(ctx context.Context, argv, env []string, log io.Writer) (*proc.Process, error) {
	if localBrowserLaunchHook != nil {
		return localBrowserLaunchHook(ctx, argv, env, log)
	}
	return proc.StartWithOutput(ctx, proc.Cmd{Argv: argv, Env: env, Setsid: true}, io.Discard, log)
}
