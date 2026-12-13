package tools

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/botdesktop"
	"github.com/syntrofic/hermes-agent-go/internal/browser"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

const (
	browserDefaultTimeout = 300
	browserMinTimeout     = 5
	browserMaxTimeout     = 1800
	browserEmptyCode      = "No code provided. Pass Python that uses the pre-imported helpers, e.g. " +
		"new_tab(\"https://example.com\") then print(page_info())."
	browserMissingHarness = "browser-harness is missing from Hermes's Python environment. " +
		"Run `hermes update` to re-sync it."
	browserSecretURL   = "Blocked: URL contains what appears to be an API key or token. Secrets must not be sent in URLs."
	browserMetadataURL = "Blocked: URL targets a cloud metadata endpoint"
	browserPrivateURL  = "Blocked: URL targets a private or internal address"
)

var browserSessionRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
var browserURLRe = regexp.MustCompile(`(?i)https?://[^\s'"` + "`" + `)\]<>]+`)
var browserTaskIDRE = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
var browserScreenshotRE = regexp.MustCompile(`(?i)((?:[A-Za-z]:[\\/]|/)[^\s"']+?\.(?:png|jpe?g|webp))`)

// Test hook: after official policy, production stays nil (missing-harness typography).
var browserExecHook func(code, session string, timeoutS int) string
var browserExecRunner func(context.Context, string, string, int, Env) string

const browserOwnTabPreamble = `# hermes: pin this named session to its own tab (once per daemon process)
def _hermes_ensure_own_tab():
    import os as _os, tempfile as _tf
    _name = _os.environ.get("BU_NAME", "default")
    try:
        from browser_harness import _ipc as _bipc
        _dpid = _bipc.pid_path(_name).read_text().strip() or "0"
    except Exception:
        _dpid = "0"
    _uid = _os.getuid() if hasattr(_os, "getuid") else 0
    _marker = _os.path.join(_tf.gettempdir(), "hermes-bu-owntab-%s-%s-%s" % (_uid, _name, _dpid))
    if _os.path.exists(_marker):
        return
    try:
        _tid = cdp("Target.createTarget", url="about:blank").get("targetId")
        if _tid:
            switch_tab(_tid)
    except Exception:
        pass
    try:
        _os.close(_os.open(_marker, _os.O_WRONLY | _os.O_CREAT | getattr(_os, "O_NOFOLLOW", 0), 0o600))
    except OSError:
        pass
_hermes_ensure_own_tab()
del _hermes_ensure_own_tab
`

func clampBrowserTimeout(args map[string]any) int {
	if _, ok := args["timeout_s"]; !ok || args["timeout_s"] == nil {
		return browserDefaultTimeout
	}
	n := argInt(args, "timeout_s", browserDefaultTimeout)
	if n < browserMinTimeout {
		return browserMinTimeout
	}
	if n > browserMaxTimeout {
		return browserMaxTimeout
	}
	return n
}

// codeURLVerdict applies the same URL pre-scan as the official runner. The
// private-address floor is relaxed only for an explicitly configured local
// backend or a permitted private-URL opt-in. Website policy and the metadata
// floor apply in every case.
func codeURLVerdict(code string, env Env) string {
	guardActive := browserSSRFGuardActive(env)
	for _, raw := range browserURLRe.FindAllString(code, -1) {
		u := strings.TrimRight(raw, ".,;")
		if urlCarriesSecret(u) {
			return browserSecretURL
		}
		if isAlwaysBlockedURL(u) {
			return browserMetadataURL
		}
		if guardActive && !isSafeURL(normalizeURLForRequest(u)) {
			return browserPrivateURL
		}
		if reason, _ := websitePolicyBlock(u, env); reason != "" {
			return reason
		}
	}
	return ""
}

func browserSSRFGuardActive(env Env) bool {
	if argBool(map[string]any{"value": browser.Policy(env.HermesHome, "allow_private_urls")}, "value", false) {
		return false
	}
	// Upstream never trusts an explicit CDP override as local. Only the
	// profile's own local Chromium route gets the private-address relaxation.
	if browser.DefaultManager.Raw(env.HermesHome) != "" {
		return true
	}
	terminal := strings.ToLower(strings.TrimSpace(os.Getenv("TERMINAL_ENV")))
	if terminal == "" || terminal == "local" {
		return browser.DefaultManager.Raw(env.HermesHome) == ""
	}
	return true
}

func loopbackHostname(host string) bool {
	host = strings.Trim(strings.ToLower(strings.TrimSpace(host)), "[]")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// BrowserExec validates official arguments and pre-scans URL literals before
// invoking the profile-scoped browser-harness runner.
func BrowserExec(args map[string]any, env Env) string {
	code, _ := args["code"].(string)
	if strings.TrimSpace(code) == "" {
		return officialJSON(map[string]any{"error": browserEmptyCode})
	}
	session := strings.TrimSpace(argString(args, "session", ""))
	if session != "" && !browserSessionRE.MatchString(session) {
		return officialJSON(map[string]any{
			"error": "Invalid session name " + pyRepr(session) + ": use 1-64 letters, digits, dashes, or underscores (e.g. 'r7k2').",
		})
	}
	if err := codeURLVerdict(code, env); err != "" {
		return officialJSON(map[string]any{"error": err})
	}
	timeout := clampBrowserTimeout(args)
	if browserExecHook != nil {
		return browserExecHook(code, session, timeout)
	}
	if browserExecRunner != nil {
		return browserExecRunner(context.Background(), code, session, timeout, env)
	}
	return runBrowserHarness(context.Background(), code, session, timeout, env)
}

type browserPython struct {
	path    string
	siteDir string
}

func findBrowserPython(env Env) (browserPython, error) {
	profile := env.HermesHome
	var interpreters []string
	if explicit := strings.TrimSpace(os.Getenv("HERMES_PYTHON")); explicit != "" {
		if python, ok := validateBrowserPython(explicit); ok {
			return python, nil
		}
		return browserPython{}, errors.New(browserMissingHarness)
	}
	if runtime.GOOS == "windows" {
		interpreters = append(interpreters,
			filepath.Join(profile, "tools", "venv", "Scripts", "python.exe"),
			filepath.Join(profile, "hermes-agent", ".venv", "Scripts", "python.exe"))
		if runtimeDir := strings.TrimSpace(os.Getenv("HERMES_RUNTIME_DIR")); runtimeDir != "" {
			interpreters = append(interpreters, filepath.Join(runtimeDir, "venv", "Scripts", "python.exe"))
		}
		if venv := strings.TrimSpace(os.Getenv("VIRTUAL_ENV")); venv != "" {
			interpreters = append(interpreters, filepath.Join(venv, "Scripts", "python.exe"))
		}
	} else {
		interpreters = append(interpreters,
			filepath.Join(profile, "tools", "venv", "bin", "python"),
			filepath.Join(profile, "hermes-agent", ".venv", "bin", "python"))
		if runtimeDir := strings.TrimSpace(os.Getenv("HERMES_RUNTIME_DIR")); runtimeDir != "" {
			interpreters = append(interpreters, filepath.Join(runtimeDir, "venv", "bin", "python"))
		}
		if venv := strings.TrimSpace(os.Getenv("VIRTUAL_ENV")); venv != "" {
			interpreters = append(interpreters, filepath.Join(venv, "bin", "python"))
		}
		for _, name := range []string{"python3", "python"} {
			if path, err := exec.LookPath(name); err == nil {
				interpreters = append(interpreters, path)
			}
		}
	}
	seen := map[string]bool{}
	for _, path := range interpreters {
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		if python, ok := validateBrowserPython(path); ok {
			return python, nil
		}
	}
	return browserPython{}, errors.New(browserMissingHarness)
}

func validateBrowserPython(path string) (browserPython, bool) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return browserPython{}, false
	}
	siteRoot := filepath.Join(filepath.Dir(path), "..", "lib")
	if runtime.GOOS == "windows" {
		siteRoot = filepath.Join(filepath.Dir(path), "..", "Lib")
	}
	matches, _ := filepath.Glob(filepath.Join(siteRoot, "python*", "site-packages", "browser_harness", "run.py"))
	if len(matches) == 0 {
		return browserPython{}, false
	}
	return browserPython{path: path, siteDir: filepath.Dir(filepath.Dir(matches[0]))}, true
}

func browserHarnessEnv(env Env, python browserPython, endpoint string) (map[string]string, string, error) {
	profile := browser.ProfileKey(env.HermesHome)
	base := proc.EnvironMap()
	base["HERMES_HOME"] = profile
	child := proc.HermesSubprocessEnv(base, false)
	profileValues := dotenv.ParseFile(filepath.Join(profile, ".env"))
	for key, value := range profileValues {
		if key == "BROWSER_USE_API_KEY" {
			child[key] = value
		}
	}
	delete(child, "PYTHONHOME")
	child["PYTHONPATH"] = python.siteDir
	child["ANONYMIZED_TELEMETRY"] = "false"
	child["PATH"] = strings.Join([]string{child["PATH"], "/usr/bin", "/bin", "/usr/sbin", "/sbin"}, string(os.PathListSeparator))
	noProxy := child["NO_PROXY"]
	if noProxy != "" && !strings.HasSuffix(noProxy, ",") {
		noProxy += ","
	}
	child["NO_PROXY"] = noProxy + "127.0.0.1,localhost,::1"
	child["no_proxy"] = child["NO_PROXY"]
	runtimeDir, err := browserHarnessRuntimeDir(profile, child)
	if err != nil {
		return nil, "", err
	}
	child["BH_RUNTIME_DIR"] = runtimeDir
	child["BH_RUNTIME_DIR_SHARED"] = "1"
	child["BH_TMP_DIR"] = filepath.Join(profile, "cache", "browser-use", "tmp")
	child["BH_TMP_DIR_SHARED"] = "1"
	if endpoint != "" {
		delete(child, "BU_CDP_URL")
		delete(child, "BU_CDP_WS")
		if strings.HasPrefix(endpoint, "http://") || strings.HasPrefix(endpoint, "https://") {
			child["BU_CDP_URL"] = endpoint
		} else {
			child["BU_CDP_WS"] = endpoint
		}
	}
	return child, profile, nil
}

func browserHarnessRuntimeDir(profile string, env map[string]string) (string, error) {
	digest := sha256.Sum256([]byte(profile))
	root := filepath.Join(profile, "cache", "browser-use", "runtime")
	if resolvedRoot, err := filepath.EvalSymlinks(root); err == nil {
		_ = os.Chmod(resolvedRoot, 0o700)
		candidate := filepath.Join(resolvedRoot, fmt.Sprintf("p-%x", digest[:6]))
		if err := os.MkdirAll(candidate, 0o700); err == nil {
			_ = os.Chmod(candidate, 0o700)
			if budget := browserRuntimePathBudget(); budget == 0 || len(candidate) <= budget {
				if err := validatePrivateRuntimeDir(candidate); err == nil {
					return candidate, nil
				}
			}
		}
	}
	// Python's temp directory can sit under a long scratch path. Browser-use
	// creates AF_UNIX sockets here, so use the shortest private system temp.
	temp := "/tmp"
	if runtime.GOOS == "windows" {
		temp = os.TempDir()
	}
	if resolved, err := filepath.EvalSymlinks(temp); err == nil {
		temp = resolved
	}
	short := filepath.Join(temp, fmt.Sprintf("hbh-%x", digest[:6]))
	if err := os.MkdirAll(short, 0o700); err != nil {
		return "", fmt.Errorf("could not create browser-harness runtime directory: %w", err)
	}
	if err := validatePrivateRuntimeDir(short); err != nil {
		return "", err
	}
	if budget := browserRuntimePathBudget(); budget > 0 && len(short) > budget {
		return "", errors.New("browser-harness runtime directory path is too long for a Unix socket")
	}
	return short, nil
}

func browserRuntimePathBudget() int {
	switch runtime.GOOS {
	case "darwin":
		return 35
	case "linux":
		return 39
	}
	return 0
}

func validatePrivateRuntimeDir(path string) error {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if filepath.Clean(resolved) != filepath.Clean(path) {
		return errors.New("browser-harness runtime directory must not traverse symbolic links")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return errors.New("browser-harness runtime directory is not private")
	}
	if runtime.GOOS != "windows" {
		owner, ok := info.Sys().(syscall.Stat_t)
		if !ok || uint64(owner.Uid) != uint64(os.Getuid()) {
			return errors.New("browser-harness runtime directory has a different owner")
		}
	}
	return nil
}

func browserWorkspace(env Env) (string, error) {
	task := browserTaskIDRE.ReplaceAllString(env.TaskID, "_")
	if task == "" {
		task = "default"
	}
	if len(task) > 80 {
		task = task[:80]
	}
	path := filepath.Join(browser.ProfileKey(env.HermesHome), "cache", "browser-use", "workspace", task)
	if err := os.MkdirAll(path, 0o700); err != nil {
		return "", err
	}
	return path, nil
}

func runBrowserHarness(ctx context.Context, code, session string, timeoutS int, env Env) string {
	python, err := findBrowserPython(env)
	if err != nil {
		return officialJSON(map[string]any{"error": browserMissingHarness})
	}
	endpoint := browser.DefaultManager.Raw(env.HermesHome)
	if endpoint != "" {
		endpoint, err = browser.Resolve(ctx, endpoint)
		if err != nil {
			return officialJSON(map[string]any{"error": browser.RedactURL(err.Error())})
		}
	} else {
		endpoint, err = browser.ConnectLocal(ctx, browser.ProfileKey(env.HermesHome), func(string, string) {})
		if err != nil {
			return officialJSON(map[string]any{"error": err.Error()})
		}
	}
	child, profile, err := browserHarnessEnv(env, python, endpoint)
	if err != nil {
		return officialJSON(map[string]any{"error": err.Error()})
	}
	workspace, err := browserWorkspace(env)
	if err != nil {
		return officialJSON(map[string]any{"error": err.Error()})
	}
	child["BH_AGENT_WORKSPACE"] = workspace
	if session != "" {
		child["BU_NAME"] = session
		code = browserOwnTabPreamble + code
	}
	task := env.TaskID
	if task == "" {
		task = "default"
	}
	// An explicit CDP endpoint is a separate browser even if this profile's
	// Bot Desktop is being used by a human. Only the local Chromium launched
	// under the published desktop environment shares the screen's lease.
	var desktop botdesktop.Desktop
	var admitted botdesktop.Lease
	fenced := false
	if browser.DefaultManager.Raw(env.HermesHome) == "" {
		desktop = botdesktop.New(profile)
		if desktop.SharesBrowser() {
			lease, leaseErr := desktop.AssertAgentMayAct()
			if leaseErr != nil {
				return officialJSON(map[string]any{"success": false, "code": "human_has_control", "error": leaseErr.Error()})
			}
			admitted, fenced = lease, true
		}
	}
	supervisor, _ := browser.DefaultManager.EnsureSupervisor(ctx, profile, task, endpoint)
	started := time.Now()
	result := proc.Run(ctx, proc.Cmd{
		Argv: []string{python.path, "-m", "browser_harness.run"}, Stdin: []byte(code),
		Env: proc.EnvList(child), Timeout: time.Duration(timeoutS) * time.Second,
		Setsid: true, MaxOutput: 8 << 20,
	})
	if result.Err != nil {
		return officialJSON(map[string]any{"error": "Failed to launch browser-use CLI: " + redact.Force(result.Err.Error())})
	}
	if result.TimedOut {
		return officialJSON(map[string]any{"error": fmt.Sprintf("browser-use exec timed out after %ds. The daemon may still be working; retry with a larger timeout_s (max %d), or split the work into several calls that append to workspace files — anything already written to the workspace is preserved.", timeoutS, browserMaxTimeout)})
	}
	if fenced && desktop.Lease().Epoch != admitted.Epoch {
		return officialJSON(map[string]any{"success": false, "code": "human_has_control", "error": "A human took over the bot's screen while this browser command ran; its result was discarded. Tell the user what you need; retry once they hand back."})
	}
	if supervisor != nil {
		if target := harnessCurrentTarget(child); target != "" {
			supervisor.SetDrivenTarget(target)
		}
	}
	stdout := string(result.Stdout)
	output := redact.Force(redact.RedactProfileVaultValues(profile, stdout))
	payload := map[string]any{"success": result.ExitCode == 0, "exit_code": result.ExitCode, "output": output, "workspace": workspace}
	if session != "" {
		payload["session"] = session
	}
	stderr := strings.TrimSpace(redact.Force(redact.RedactProfileVaultValues(profile, string(result.Stderr))))
	if len([]rune(stderr)) > 4000 {
		stderr = string([]rune(stderr)[:4000]) + "\n… (stderr truncated)"
	}
	if stderr != "" {
		payload["stderr"] = stderr
	}
	matches := browserScreenshotRE.FindAllString(stdout, -1)
	for i := len(matches) - 1; i >= 0; i-- {
		path := strings.TrimRight(matches[i], ".,;")
		info, err := os.Stat(path)
		if err == nil && info.Mode().IsRegular() && info.ModTime().Unix() >= started.Unix()-1 {
			payload["screenshot_path"] = path
			break
		}
	}
	return officialJSON(payload)
}

// harnessEndpointName follows browser_harness._ipc's shared-runtime naming.
// This profile always uses a shared runtime, so a named daemon is
// bu-<BU_NAME>; the isolated bu.sock/bu.port form is retained for completeness.
func harnessEndpointName(env map[string]string, suffix string) string {
	shared := env["BH_RUNTIME_DIR_SHARED"] == "1" || env["BH_RUNTIME_DIR_SHARED"] == "" && (env["BH_RUNTIME_DIR"] != "" || env["BH_TMP_DIR"] != "")
	if shared {
		name := env["BU_NAME"]
		if name == "" {
			name = "default"
		}
		return "bu-" + name + suffix
	}
	return "bu" + suffix
}

func harnessRuntimeDir(env map[string]string) string {
	if dir := env["BH_RUNTIME_DIR"]; dir != "" {
		return dir
	}
	if dir := env["BH_TMP_DIR"]; dir != "" {
		return dir
	}
	if root := env["BH_HOME"]; root != "" {
		return filepath.Join(root, "runtime")
	}
	if root := env["BROWSER_HARNESS_HOME"]; root != "" {
		return filepath.Join(root, "runtime")
	}
	if config := env["XDG_CONFIG_HOME"]; config != "" {
		return filepath.Join(config, "browser-harness", "runtime")
	}
	if home := env["HOME"]; home != "" {
		return filepath.Join(home, ".config", "browser-harness", "runtime")
	}
	return ""
}

func harnessEndpointPath(env map[string]string, suffix string) string {
	dir := harnessRuntimeDir(env)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, harnessEndpointName(env, suffix))
}

// harnessCurrentTarget queries the daemon's own current-tab IPC endpoint. It
// returns an empty string for any unavailable or malformed endpoint, matching
// upstream's optional probe. Production uses the host platform.
func harnessCurrentTarget(env map[string]string) string {
	return harnessCurrentTargetOn(runtime.GOOS, env, time.Second*2)
}

func harnessCurrentTargetOn(platform string, env map[string]string, timeout time.Duration) string {
	if timeout <= 0 {
		return ""
	}
	var conn net.Conn
	var err error
	if platform == "windows" {
		path := harnessEndpointPath(env, ".port")
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return ""
		}
		var record struct {
			Port  json.Number `json:"port"`
			Token string      `json:"token"`
		}
		if json.Unmarshal([]byte(strings.TrimPrefix(string(raw), "\ufeff")), &record) != nil {
			return ""
		}
		port, portErr := record.Port.Int64()
		if portErr != nil || port < 1 || port > 65535 {
			return ""
		}
		conn, err = net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", fmt.Sprint(port)), timeout)
		if err == nil {
			request := map[string]any{"meta": "current_tab"}
			if record.Token != "" {
				request["token"] = record.Token
			}
			return harnessExchangeCurrentTarget(conn, request, timeout)
		}
	} else {
		path := harnessEndpointPath(env, ".sock")
		if path == "" {
			return ""
		}
		if resolved, resolveErr := filepath.EvalSymlinks(path); resolveErr == nil {
			path = resolved
		}
		conn, err = net.DialTimeout("unix", path, timeout)
		if err == nil {
			return harnessExchangeCurrentTarget(conn, map[string]any{"meta": "current_tab"}, timeout)
		}
	}
	return ""
}

func harnessExchangeCurrentTarget(conn net.Conn, request map[string]any, timeout time.Duration) string {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	encoded, err := json.Marshal(request)
	if err != nil {
		return ""
	}
	encoded = append(encoded, '\n')
	for len(encoded) > 0 {
		n, writeErr := conn.Write(encoded)
		if writeErr != nil {
			return ""
		}
		encoded = encoded[n:]
	}
	reader := bufio.NewReader(io.LimitReader(conn, 1<<16))
	line, err := reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return ""
	}
	if len(line) > 1<<16 {
		return ""
	}
	var reply struct {
		TargetID string `json:"targetId"`
	}
	if json.Unmarshal([]byte(line), &reply) != nil {
		return ""
	}
	return reply.TargetID
}
