package computeruse

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/botdesktop"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

type OpenFunc func(context.Context, mcp.Server, func(string) string) (*mcp.Session, error)
type RunnerFunc func(time.Duration, string, ...string) (string, int)
type EnvRunnerFunc func(time.Duration, string, map[string]string, ...string) (string, int)

type Manager struct {
	mu       sync.Mutex
	backends map[string]*Backend
	open     OpenFunc
	run      RunnerFunc
	runEnv   EnvRunnerFunc
}

func NewManager() *Manager {
	return &Manager{backends: map[string]*Backend{}, open: mcp.Connect, run: RunDriver, runEnv: RunDriverWithEnv}
}

func SessionKey(profileHome, sessionID string) string {
	if profileHome == "" {
		profileHome = home.Dir()
	}
	return profileHome + "\x00" + sessionID
}

func (m *Manager) Get(ctx context.Context, profileHome, sessionID string, unrestricted bool) (*Backend, error) {
	key := SessionKey(profileHome, sessionID)
	settings := LoadSettings(profileHome)
	mode := settings.PermissionMode
	if unrestricted {
		mode = "unrestricted"
	}
	desktop := botdesktop.New(profileHome)
	display := desktop.PublishedEnv()["DISPLAY"]
	m.mu.Lock()
	defer m.mu.Unlock()
	if backend := m.backends[key]; backend != nil {
		if backend.mode == mode && backend.display == display {
			return backend, nil
		}
		delete(m.backends, key)
		go backend.Stop()
	}
	backend := &Backend{
		manager: m, profileHome: profileHome, settings: settings, mode: mode,
		display: display, schemas: map[string]map[string]any{}, capabilities: map[string]map[string]bool{},
		id: "hermes-" + randomHex(6),
	}
	if err := backend.start(ctx); err != nil {
		return nil, err
	}
	m.backends[key] = backend
	return backend, nil
}

func (m *Manager) Release(profileHome, sessionID string) bool {
	key := SessionKey(profileHome, sessionID)
	m.mu.Lock()
	backend := m.backends[key]
	delete(m.backends, key)
	m.mu.Unlock()
	if backend == nil {
		return false
	}
	backend.Stop()
	return true
}

func (m *Manager) Close() {
	m.mu.Lock()
	backends := m.backends
	m.backends = map[string]*Backend{}
	m.mu.Unlock()
	for _, backend := range backends {
		backend.Stop()
	}
}

var defaultManager = NewManager()

func Get(ctx context.Context, profileHome, sessionID string, unrestricted bool) (*Backend, error) {
	return defaultManager.Get(ctx, profileHome, sessionID, unrestricted)
}

func Release(profileHome, sessionID string) bool {
	return defaultManager.Release(profileHome, sessionID)
}

type Backend struct {
	manager      *Manager
	profileHome  string
	settings     Settings
	mode         string
	display      string
	id           string
	driver       string
	command      string
	mcpArgs      []string
	session      *mcp.Session
	schemas      map[string]map[string]any
	capabilities map[string]map[string]bool

	activePID        int
	activeWindowID   int
	lastApp          string
	lastTargetPID    int
	lastTargetWindow int
	snapshotTokens   map[int]string
	sessionMu        sync.Mutex
	daemon           *embeddedDaemon
}

func randomHex(n int) string {
	bytes := make([]byte, n)
	if _, err := rand.Read(bytes); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return base64.RawURLEncoding.EncodeToString(bytes)
}

func (b *Backend) start(ctx context.Context) error {
	open, run := OpenFunc(mcp.Connect), RunDriver
	runEnv, runProbe := EnvRunnerFunc(RunDriverWithEnv), RunnerFunc(run)
	if b.manager != nil {
		if b.manager.open != nil {
			open = b.manager.open
		}
		if b.manager.run != nil {
			run = b.manager.run
		}
		if b.manager.runEnv != nil {
			runEnv = b.manager.runEnv
		}
	}
	b.driver = ResolveDriver(b.profileHome)
	if b.driver == "" {
		return errors.New("computer_use backend unavailable: cua-driver is not installed. Run `hermes computer-use install`.")
	}
	if _, reason := Contract(b.driver, run); reason != "" {
		return fmt.Errorf("cua-driver is not ready: %s. Run `hermes computer-use install` to repair it.", reason)
	}
	if err := SignedApp(b.driver, run, b.settings.AllowUnsignedDriver); err != nil {
		return err
	}
	b.command, b.mcpArgs = MCPInvocation(b.driver, b.settings, Runner(runProbe))
	env := DriverChildEnv(b.profileHome, b.settings)
	if b.mode != "standard" {
		env["CUA_DRIVER_PERMISSION_MODE"] = b.mode
		if b.mode == "unrestricted" {
			env["CUA_DRIVER_DANGEROUSLY_BYPASS_APPROVALS"] = "1"
		}
		daemon, err := startEmbeddedDaemon(ctx, b, runProbe, runEnv, env)
		if err != nil {
			return err
		}
		b.daemon = daemon
		b.mcpArgs = append(append([]string{}, b.mcpArgs...), "--embedded", "--socket", daemon.socket)
	}
	server := mcp.Server{Name: "cua-driver", Command: b.command, Args: b.mcpArgs, Env: env}
	session, err := open(ctx, server, os.Getenv)
	if err != nil {
		if b.daemon != nil {
			b.daemon.stop(b, run, runEnv)
		}
		return fmt.Errorf("computer_use backend unavailable: %s", mcp.SanitizeError(err.Error()))
	}
	b.session = session
	b.schemas, b.capabilities = map[string]map[string]any{}, map[string]map[string]bool{}
	for _, tool := range session.Tools {
		b.schemas[tool.Name] = tool.InputSchema
		capabilities := map[string]bool{}
		for _, capability := range tool.Capabilities {
			capabilities[capability] = true
		}
		b.capabilities[tool.Name] = capabilities
	}
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if _, err := session.CallToolRaw(callCtx, "start_session", map[string]any{"session": b.id}); err != nil {
		_ = session.Close()
		if b.daemon != nil {
			b.daemon.stop(b, runProbe, runEnv)
		}
		return fmt.Errorf("cua-driver start_session failed: %s", err)
	}
	if b.settings.MaxImageDimension > 0 {
		_, _ = session.CallToolRaw(callCtx, "set_config", map[string]any{"session": b.id, "max_image_dimension": b.settings.MaxImageDimension})
	}
	if b.settings.NoOverlay {
		_, _ = session.CallToolRaw(callCtx, "set_agent_cursor_enabled", map[string]any{"session": b.id, "enabled": false, "cursor_id": b.id})
	}
	return nil
}

func (b *Backend) Stop() {
	b.sessionMu.Lock()
	defer b.sessionMu.Unlock()
	if b.session != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, _ = b.session.CallToolRaw(ctx, "end_session", map[string]any{"session": b.id})
		cancel()
		_ = b.session.Close()
		b.session = nil
	}
	if b.daemon != nil {
		run := RunDriver
		runEnv := EnvRunnerFunc(RunDriverWithEnv)
		if b.manager != nil && b.manager.run != nil {
			run = b.manager.run
		}
		if b.manager != nil && b.manager.runEnv != nil {
			runEnv = b.manager.runEnv
		}
		b.daemon.stop(b, run, runEnv)
		b.daemon = nil
	}
}

func (b *Backend) withSession(ctx context.Context, fn func(context.Context, *mcp.Session) error) error {
	b.sessionMu.Lock()
	defer b.sessionMu.Unlock()
	if b.session == nil {
		return errors.New("computer_use backend is stopped")
	}
	return fn(ctx, b.session)
}

func (b *Backend) CallTool(ctx context.Context, name string, args map[string]any) (mcp.CallToolRawResult, error) {
	if args == nil {
		args = map[string]any{}
	}
	args = copyMap(args)
	args["session"] = b.id
	var result mcp.CallToolRawResult
	err := b.withSession(ctx, func(ctx context.Context, session *mcp.Session) error {
		callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		var err error
		result, err = session.CallToolRaw(callCtx, name, args)
		return err
	})
	return result, err
}

func copyMap(input map[string]any) map[string]any {
	out := make(map[string]any, len(input)+1)
	for key, value := range input {
		out[key] = value
	}
	return out
}

func (b *Backend) hasTool(name string) bool {
	_, ok := b.schemas[name]
	return ok
}

func (b *Backend) supportsProperty(tool, property string) bool {
	schema := b.schemas[tool]
	properties, _ := schema["properties"].(map[string]any)
	_, ok := properties[property]
	return ok
}

func (b *Backend) supportsCapability(tool, capability string) bool {
	return b.capabilities[tool][capability]
}

func (b *Backend) clearTarget() {
	b.activePID, b.activeWindowID, b.lastApp = 0, 0, ""
	b.lastTargetPID, b.lastTargetWindow = 0, 0
	b.snapshotTokens = map[int]string{}
}

func (b *Backend) setTarget(window Window, app string) {
	b.activePID, b.activeWindowID = window.PID, window.WindowID
	b.lastTargetPID, b.lastTargetWindow = window.PID, window.WindowID
	if b.lastApp == "" || app != "" {
		b.lastApp = window.AppName
		if b.lastApp == "" {
			b.lastApp = app
		}
	}
	b.snapshotTokens = map[int]string{}
}

func (b *Backend) action(name string, args map[string]any, injectSession bool) ActionResult {
	args = copyMap(args)
	if !injectSession {
		delete(args, "session")
		return b.actionWithoutSession(name, args)
	}
	return b.actionWithSession(name, args)
}

func (b *Backend) actionWithoutSession(name string, args map[string]any) ActionResult {
	var result mcp.CallToolRawResult
	err := b.withSession(context.Background(), func(ctx context.Context, session *mcp.Session) error {
		callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		var err error
		result, err = session.CallToolRaw(callCtx, name, args)
		return err
	})
	if err != nil {
		return ActionResult{OK: false, Action: name, Message: "cua-driver error: " + err.Error()}
	}
	return actionFromResult(name, result, "")
}

func (b *Backend) actionWithSession(name string, args map[string]any) ActionResult {
	result, err := b.CallTool(context.Background(), name, args)
	if err != nil {
		return ActionResult{OK: false, Action: name, Message: "cua-driver error: " + err.Error()}
	}
	delivery, _ := args["delivery_mode"].(string)
	return actionFromResult(name, result, delivery)
}

func (b *Backend) injectElementToken(name string, args map[string]any) (ActionResult, bool) {
	index, ok := intField(args, "element_index")
	if !ok {
		return ActionResult{}, false
	}
	tokenOnly := b.supportsProperty(name, "element_token") && !b.supportsProperty(name, "element_index")
	token := b.snapshotTokens[index]
	if token != "" && (b.supportsProperty(name, "element_token") || b.supportsCapability(name, "accessibility.element_tokens")) {
		args["element_token"] = token
		if tokenOnly {
			delete(args, "element_index")
		}
	} else if tokenOnly {
		return ActionResult{OK: false, Action: name, Code: "stale_element", Message: fmt.Sprintf("element %d has no token from the latest capture — call capture first", index)}, true
	}
	return ActionResult{}, false
}

func (b *Backend) inputAction(name string, args map[string]any, delivery string, bringToFront bool) ActionResult {
	if delivery == "" || delivery == "background" {
		delivery = ""
	} else if delivery == "foreground" {
		if !b.supportsProperty(name, "delivery_mode") {
			return ActionResult{OK: false, Action: name, DeliveryMode: delivery, Code: "foreground_unsupported", Message: "The connected cua-driver action schema does not accept delivery_mode, so foreground delivery is unavailable. Use another verified rung without assuming the reported package version describes the live schema."}
		}
		args["delivery_mode"] = delivery
	} else {
		return ActionResult{OK: false, Action: name, DeliveryMode: delivery, Code: "bad_delivery_mode", Message: "unknown delivery_mode — use background|foreground."}
	}
	if bringToFront {
		if delivery != "foreground" {
			return ActionResult{OK: false, Action: name, Code: "bring_to_front_requires_foreground", Message: "bring_to_front requires delivery_mode='foreground'."}
		}
		if !b.hasTool("bring_to_front") || b.activePID == 0 || b.activeWindowID == 0 {
			return ActionResult{OK: false, Action: name, DeliveryMode: delivery, Code: "bring_to_front_target_required", Message: "Capture an exact target before requesting persistent foreground focus."}
		}
		focused := b.action("bring_to_front", map[string]any{"pid": b.activePID, "window_id": b.activeWindowID}, false)
		if !focused.OK {
			return focused
		}
	}
	if refusal, handled := b.injectElementToken(name, args); handled {
		return refusal
	}
	result := b.action(name, args, true)
	if bringToFront && result.Meta != nil {
		result.Meta["foreground_focus"] = map[string]any{"invoked": true, "tool": "bring_to_front"}
	}
	return result
}

type embeddedDaemon struct {
	socket   string
	process  *proc.Process
	stopOnce sync.Once
}

const embeddedDaemonStartupTimeout = 15 * time.Second

func startEmbeddedDaemon(parent context.Context, b *Backend, run RunnerFunc, runEnv EnvRunnerFunc, env map[string]string) (*embeddedDaemon, error) {
	ctx, cancel := context.WithTimeout(parent, embeddedDaemonStartupTimeout)
	defer cancel()
	manifestPath := strings.TrimSpace(b.settings.CapabilityManifest)
	if manifestPath != "" {
		if strings.HasPrefix(manifestPath, "~/") {
			if userHome, err := os.UserHomeDir(); err == nil {
				manifestPath = filepath.Join(userHome, manifestPath[2:])
			}
		}
		absolute, err := filepath.Abs(manifestPath)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(absolute)
		if err != nil || !info.Mode().IsRegular() {
			return nil, errors.New(fmt.Sprintf("capability manifest not found: %s", absolute))
		}
		manifestPath = absolute
	}
	if b.mode == "bounded" && manifestPath == "" {
		return nil, errors.New("bounded permission mode requires computer_use.capability_manifest")
	}
	applies := manifestPath != "" && (b.mode == "bounded" || modeIndependentManifest(manifestPath))
	temp := os.TempDir()
	if runtime.GOOS != "windows" && len(temp)+len(b.id)+16 > 100 {
		temp = "/tmp"
	}
	daemon := &embeddedDaemon{socket: filepath.Join(temp, "hc-"+randomHex(6)+".sock")}
	if runtime.GOOS == "windows" {
		daemon.socket = `\\.\pipe\hermes-cua-` + randomHex(6)
	}
	serveArgs := []string{"serve", "--embedded", "--socket", daemon.socket, "--no-permissions-gate", "--permission-mode", b.mode}
	if b.mode == "unrestricted" {
		serveArgs = append(serveArgs, "--dangerously-bypass-approvals")
	}
	if applies {
		serveArgs = append(serveArgs, "--capability-manifest", manifestPath, "--approve-capability-manifest")
	}
	if b.settings.NoOverlay {
		if help, _ := run(3*time.Second, b.driver, "--help"); strings.Contains(help, "--no-overlay") {
			serveArgs = append(serveArgs, "--no-overlay")
		}
	}
	argv := append([]string{b.driver}, serveArgs...)
	if runtime.GOOS == "darwin" {
		resolved, err := filepath.EvalSymlinks(b.driver)
		if err != nil {
			return nil, err
		}
		head, ok := strings.CutSuffix(resolved, ".app/Contents/MacOS/cua-driver")
		if !ok {
			return nil, errors.New("CuaDriver.app is required for private computer-use sessions on macOS")
		}
		argv = append([]string{"/usr/bin/open", "-n", "-g", "-a", head + ".app", "--args"}, serveArgs...)
	}
	process, err := proc.Start(context.Background(), proc.Cmd{Argv: argv, Env: proc.EnvList(env), Drain: time.Second})
	if err != nil {
		return nil, err
	}
	daemon.process = process
	for _, output := range []io.ReadCloser{process.Stdout, process.Stderr} {
		if output != nil {
			go func(output io.ReadCloser) { _, _ = io.Copy(io.Discard, output) }(output)
		}
	}
	type processExit struct {
		code int
		err  error
	}
	done := make(chan processExit, 1)
	go func() {
		code, err := process.Wait()
		done <- processExit{code: code, err: err}
	}()
	for {
		if result := proc.Run(ctx, proc.Cmd{Argv: []string{b.driver, "status", "--socket", daemon.socket}, Env: proc.EnvList(env), Timeout: 2 * time.Second, MaxOutput: 4096}); result.Err == nil && result.ExitCode == 0 {
			return daemon, nil
		}
		select {
		case exit := <-done:
			if runtime.GOOS == "darwin" && exit.code == 0 {
				// `open` exits after handing the daemon to LaunchServices.
				done = nil
				continue
			}
			daemon.stop(b, run, runEnv)
			return nil, errors.New("embedded cua-driver exited during startup")
		case <-ctx.Done():
			daemon.stop(b, run, runEnv)
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, errors.New("embedded cua-driver startup timed out")
			}
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func modeIndependentManifest(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	value, err := pyval.FromYAML(data)
	if err != nil {
		return false
	}
	row, ok := value.(*pyval.Map)
	if !ok {
		return false
	}
	version, ok := row.M["version"].(int64)
	return ok && version >= 3
}

func (d *embeddedDaemon) stop(b *Backend, run RunnerFunc, runEnv EnvRunnerFunc) {
	if d == nil {
		return
	}
	d.stopOnce.Do(func() {
		env := DriverChildEnv(b.profileHome, b.settings)
		env["CUA_DRIVER_PERMISSION_MODE"] = b.mode
		if b.mode == "unrestricted" {
			env["CUA_DRIVER_DANGEROUSLY_BYPASS_APPROVALS"] = "1"
		}
		if runEnv == nil {
			runEnv = func(timeout time.Duration, path string, env map[string]string, args ...string) (string, int) {
				return run(timeout, path, args...)
			}
		}
		_, _ = runEnv(3*time.Second, b.driver, env, "stop", "--socket", d.socket)
		if d.process != nil {
			select {
			case <-d.process.Exited():
			case <-time.After(250 * time.Millisecond):
				d.process.KillTree()
				_, _ = d.process.Wait()
			}
			d.process = nil
		}
		if runtime.GOOS != "windows" {
			_ = os.Remove(d.socket)
		}
	})
}
