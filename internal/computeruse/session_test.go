package computeruse

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/botdesktop"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
)

type mockBackend struct {
	mu       sync.Mutex
	session  *mcp.Session
	schemas  map[string]map[string]any
	calls    []mockCall
	fallback func(string, map[string]any) mcp.CallToolRawResult
}

type mockCall struct {
	name string
	args map[string]any
}

func newMockBackend(t *testing.T, handler func(string, map[string]any, int) mcp.CallToolRawResult) *mockBackend {
	t.Helper()
	backend := &mockBackend{}
	t.Helper()
	call := 0
	session := mcp.ConnectMock("cua-driver", []mcp.Tool{
		{Name: "start_session", InputSchema: map[string]any{}},
		{Name: "end_session", InputSchema: map[string]any{}},
		{Name: "list_windows", InputSchema: map[string]any{}},
		{Name: "list_apps", InputSchema: map[string]any{}},
		{Name: "get_window_state", InputSchema: map[string]any{"properties": map[string]any{"tree_format": map[string]any{"enum": []any{"elements"}}}}},
		{Name: "screenshot", InputSchema: map[string]any{}},
		{Name: "get_desktop_state", InputSchema: map[string]any{}},
		{Name: "get_config", InputSchema: map[string]any{}},
		{Name: "set_config", InputSchema: map[string]any{}},
		{Name: "click", InputSchema: map[string]any{"properties": map[string]any{"element_index": map[string]any{}, "element_token": map[string]any{}, "delivery_mode": map[string]any{}}}},
		{Name: "double_click", InputSchema: map[string]any{"properties": map[string]any{"delivery_mode": map[string]any{}}}},
		{Name: "drag", InputSchema: map[string]any{"properties": map[string]any{"delivery_mode": map[string]any{}}}},
		{Name: "scroll", InputSchema: map[string]any{"properties": map[string]any{"delivery_mode": map[string]any{}}}},
		{Name: "type_text", InputSchema: map[string]any{"properties": map[string]any{"delivery_mode": map[string]any{}}}},
		{Name: "press_key", InputSchema: map[string]any{"properties": map[string]any{"delivery_mode": map[string]any{}}}},
		{Name: "hotkey", InputSchema: map[string]any{"properties": map[string]any{"delivery_mode": map[string]any{}}}},
		{Name: "set_value", InputSchema: map[string]any{"properties": map[string]any{"element_index": map[string]any{}, "element_token": map[string]any{}}}},
		{Name: "bring_to_front", InputSchema: map[string]any{}},
	}, func(_ context.Context, name string, args map[string]any) (string, error) {
		backend.mu.Lock()
		backend.calls = append(backend.calls, mockCall{name: name, args: copyMap(args)})
		backend.mu.Unlock()
		call++
		result := handler(name, args, call)
		data, _ := json.Marshal(result)
		return string(data), nil
	})
	backend.session = session
	return backend
}

func (m *mockBackend) backend(profile string) *Backend {
	schemas := map[string]map[string]any{}
	for _, tool := range m.session.Tools {
		schemas[tool.Name] = tool.InputSchema
	}
	return &Backend{profileHome: profile, settings: LoadSettings(profile), id: "test-session", session: m.session, schemas: schemas, capabilities: map[string]map[string]bool{}, snapshotTokens: map[int]string{}}
}

func (m *mockBackend) callCount(name string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for _, call := range m.calls {
		if call.name == name {
			count++
		}
	}
	return count
}

func (m *mockBackend) lastCall(name string) mockCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.calls) - 1; i >= 0; i-- {
		if m.calls[i].name == name {
			return m.calls[i]
		}
	}
	return mockCall{}
}

func testCaptureResult(elements int) mcp.CallToolRawResult {
	items := []any{}
	for i := 1; i <= elements; i++ {
		items = append(items, map[string]any{"element_index": i, "role": "AXButton", "label": "Button", "element_token": "token-" + string(rune('a'+i%26)), "frame": map[string]any{"x": i * 10, "y": 20, "w": 5, "h": 5}})
	}
	return mcp.CallToolRawResult{
		Content:           []mcp.ContentPart{{Type: "text", Text: `{"window_title":"Test Window"}`}},
		StructuredContent: map[string]any{"window_title": "Test Window", "elements": items},
	}
}

func TestCaptureUsesStickyTargetAndFreshElementTokens(t *testing.T) {
	profile := t.TempDir()
	mock := newMockBackend(t, func(name string, args map[string]any, call int) mcp.CallToolRawResult {
		switch name {
		case "list_windows":
			return mcp.CallToolRawResult{StructuredContent: map[string]any{"windows": []any{
				map[string]any{"app_name": "Notes", "pid": 42, "window_id": 77, "title": "Note", "z_index": 2},
				map[string]any{"app_name": "Browser", "pid": 43, "window_id": 88, "title": "Page", "z_index": 1},
			}}}
		case "get_window_state":
			result := testCaptureResult(1)
			result.StructuredContent["elements"] = []any{map[string]any{"element_index": 1, "role": "AXButton", "label": "Save", "element_token": "snapshot-" + string(rune('0'+call)), "frame": map[string]any{"x": 10, "y": 20, "w": 30, "h": 10}}}
			return result
		case "click":
			return mcp.CallToolRawResult{StructuredContent: map[string]any{"ok": true, "verified": true, "effect": "confirmed", "message": "clicked"}}
		}
		return mcp.CallToolRawResult{}
	})
	backend := mock.backend(profile)
	capture, err := backend.Capture(context.Background(), "som", "Notes", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if capture.App != "Notes" || len(capture.Elements) != 1 || capture.WindowTitle != "Test Window" {
		t.Fatalf("capture %+v", capture)
	}
	firstToken := backend.snapshotTokens[1]
	if firstToken == "" {
		t.Fatal("element token missing")
	}
	if _, err := backend.Capture(context.Background(), "som", "Notes", nil, nil); err != nil {
		t.Fatal(err)
	}
	element := 1
	result := backend.Click(&element, nil, nil, "left", 1, nil, "background", false)
	if !result.OK {
		t.Fatalf("click %+v", result)
	}
	click := mock.lastCall("click")
	if click.args["element_token"] != backend.snapshotTokens[1] || click.args["element_token"] == firstToken {
		t.Fatalf("stale token reused: %#v", click.args)
	}
	if click.args["pid"] != 42 || click.args["window_id"] != 77 {
		t.Fatalf("sticky target changed: %#v", click.args)
	}
}

func TestTokenOnlyDriverRefusesStaleElement(t *testing.T) {
	profile := t.TempDir()
	mock := newMockBackend(t, func(string, map[string]any, int) mcp.CallToolRawResult {
		return mcp.CallToolRawResult{}
	})
	backend := mock.backend(profile)
	backend.activePID, backend.activeWindowID = 10, 20
	backend.schemas["click"] = map[string]any{"properties": map[string]any{"element_token": map[string]any{}}}
	element := 1
	result := backend.Click(&element, nil, nil, "left", 1, nil, "background", false)
	if result.OK || result.Code != "stale_element" || mock.callCount("click") != 0 {
		t.Fatalf("stale element reached driver: %+v", result)
	}
}

func TestForegroundRequiresLiveSchemaAndSeparateFocus(t *testing.T) {
	profile := t.TempDir()
	mock := newMockBackend(t, func(name string, _ map[string]any, _ int) mcp.CallToolRawResult {
		if name == "bring_to_front" {
			return mcp.CallToolRawResult{StructuredContent: map[string]any{"ok": true}}
		}
		return mcp.CallToolRawResult{StructuredContent: map[string]any{"ok": true}}
	})
	backend := mock.backend(profile)
	backend.activePID, backend.activeWindowID = 10, 20
	backend.schemas["click"] = map[string]any{"properties": map[string]any{"x": map[string]any{}, "y": map[string]any{}}}
	x, y := 1, 2
	result := backend.Click(nil, &x, &y, "left", 1, nil, "foreground", false)
	if result.OK || result.Code != "foreground_unsupported" || mock.callCount("click") != 0 {
		t.Fatalf("foreground silently downgraded: %+v", result)
	}
	backend.schemas["click"] = map[string]any{"properties": map[string]any{"x": map[string]any{}, "y": map[string]any{}, "delivery_mode": map[string]any{}}}
	result = backend.Click(nil, &x, &y, "left", 1, nil, "foreground", true)
	if !result.OK || mock.callCount("bring_to_front") != 1 {
		t.Fatalf("focus not invoked: %+v", result)
	}
	focus := mock.lastCall("bring_to_front")
	if _, exists := focus.args["session"]; exists {
		t.Fatalf("standalone focus received session: %#v", focus.args)
	}
	if got := mock.lastCall("click").args["delivery_mode"]; got != "foreground" {
		t.Fatalf("delivery mode %#v", got)
	}
}

func TestToolRefusesHumanLeaseBeforeDriverStart(t *testing.T) {
	profile := t.TempDir()
	desktop := botdesktop.New(profile)
	if _, _, err := desktop.Transition("viewer", "typing", true, false); err != nil {
		t.Fatal(err)
	}
	started, approved, backendCalls := false, false, false
	tool := Tool{
		ProfileHome: profile, SessionID: "session",
		Start:    func(context.Context) error { started = true; return nil },
		Approval: func(string, string, string) (string, bool) { approved = true; return "once", true },
		Get:      func(context.Context, string, string, bool) (*Backend, error) { backendCalls = true; return nil, nil },
	}
	result := tool.Run(context.Background(), map[string]any{"action": "capture"})
	if started || approved || backendCalls || !strings.Contains(result, "human_has_control") {
		t.Fatalf("human lease bypassed: %s", result)
	}
}

func TestToolApprovalScopesAndUnsafeBlocks(t *testing.T) {
	profile := t.TempDir()
	desktop := botdesktop.New(profile)
	_ = desktop
	patterns := []string{}
	tool := Tool{
		ProfileHome: profile, SessionID: "session",
		Approval: func(pattern, _, _ string) (string, bool) { patterns = append(patterns, pattern); return "once", true },
		Get: func(context.Context, string, string, bool) (*Backend, error) {
			return &Backend{profileHome: profile, id: "test"}, nil
		},
	}
	result := tool.Run(context.Background(), map[string]any{"action": "key", "keys": "cmd+shift+q"})
	if !strings.Contains(result, "blocked key combo") || len(patterns) != 0 {
		t.Fatalf("unsafe key prompted: %s %v", result, patterns)
	}
	result = tool.Run(context.Background(), map[string]any{"action": "key", "keys": "cmd+s", "delivery_mode": "foreground", "bring_to_front": true})
	if strings.Join(patterns, ",") != "cua:key:foreground,cua:bring_to_front:foreground" {
		t.Fatalf("approval scopes %v", patterns)
	}
}

func TestToolDropsCaptureWhenLeaseChanges(t *testing.T) {
	profile := t.TempDir()
	desktop := botdesktop.New(profile)
	admitted, err := desktop.AssertAgentMayAct()
	if err != nil {
		t.Fatal(err)
	}
	tool := Tool{
		ProfileHome: profile, SessionID: "session",
		Fence: &changingFence{desktop: desktop, admitted: admitted},
		Get:   func(context.Context, string, string, bool) (*Backend, error) { return &Backend{}, nil },
	}
	result := tool.Run(context.Background(), map[string]any{"action": "wait", "seconds": 0})
	if !strings.Contains(result, "human_has_control") || strings.Contains(result, "waited") {
		t.Fatalf("takeover result leaked: %s", result)
	}
}

type changingFence struct {
	desktop  botdesktop.Desktop
	admitted botdesktop.Lease
	changed  bool
}

func (f *changingFence) Lease() botdesktop.Lease {
	if !f.changed {
		f.changed = true
		if _, _, err := f.desktop.Transition("viewer", "typing", true, false); err != nil {
			panic(err)
		}
	}
	return f.desktop.Lease()
}

func (f *changingFence) AssertAgentMayAct() (botdesktop.Lease, error) {
	return f.desktop.AssertAgentMayAct()
}

func TestDriverResolutionUsesSharedPMPaths(t *testing.T) {
	profile := t.TempDir()
	t.Setenv("HERMES_RUNTIME_DIR", "")
	t.Setenv("HERMES_CUA_DRIVER_CMD", "")
	path := filepath.Join(PackageStoreRoot(profile), "cua-driver-"+DriverVersion, DriverExecutable(""))
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "darwin" {
		path = filepath.Join(PackageStoreRoot(profile), "cua-driver-"+DriverVersion, "CuaDriver.app", "Contents", "MacOS", "cua-driver")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, []byte("fake"), 0700); err != nil {
		t.Fatal(err)
	}
	if got := ResolveDriver(profile); got != path {
		t.Fatalf("resolved %q want %q", got, path)
	}
}

func TestContractRejectsIncompleteManifest(t *testing.T) {
	version, reason := Contract("/driver", func(time.Duration, string, ...string) (string, int) {
		return `{"binary_version":"0.52.0","mcp_invocation":{"args":["mcp"]},"subcommands":[]}`, 0
	})
	if version != "0.52.0" || !strings.Contains(reason, "mcp --grant") {
		t.Fatalf("contract %q %q", version, reason)
	}
}

func TestScrollCoordinateAxesAreIndependent(t *testing.T) {
	profile := t.TempDir()
	mock := newMockBackend(t, func(string, map[string]any, int) mcp.CallToolRawResult {
		return mcp.CallToolRawResult{StructuredContent: map[string]any{"ok": true}}
	})
	backend := mock.backend(profile)
	backend.activePID, backend.activeWindowID = 10, 20
	backend.schemas["scroll"] = map[string]any{"properties": map[string]any{"x": map[string]any{}, "y": map[string]any{}}}
	tool := Tool{ProfileHome: profile, SessionID: "session"}

	assertCall := func(args map[string]any, wantX, wantY any) {
		t.Helper()
		before := mock.callCount("scroll")
		result := tool.dispatch(context.Background(), backend, "scroll", args)
		var payload map[string]any
		if err := json.Unmarshal([]byte(result), &payload); err != nil {
			t.Fatal(err)
		}
		if payload["ok"] != true || mock.callCount("scroll") != before+1 {
			t.Fatalf("scroll result %s", result)
		}
		call := mock.lastCall("scroll")
		if fmt.Sprint(call.args["x"]) != fmt.Sprint(wantX) || fmt.Sprint(call.args["y"]) != fmt.Sprint(wantY) {
			t.Fatalf("scroll axes args=%#v want x=%#v y=%#v", call.args, wantX, wantY)
		}
	}

	assertCall(map[string]any{"coordinate": []any{nil, 100}}, nil, float64(100))
	backend.schemas["scroll"] = map[string]any{"properties": map[string]any{"x": map[string]any{}, "y": map[string]any{}}}
	assertCall(map[string]any{"coordinate": []any{nil, 100}}, nil, float64(100))
	assertCall(map[string]any{"coordinate": []any{40, nil}}, float64(40), nil)
	assertCall(map[string]any{"coordinate": []any{40, 100}}, float64(40), float64(100))
	backend.schemas["scroll"] = map[string]any{"properties": map[string]any{"x": map[string]any{}}}
	assertCall(map[string]any{"coordinate": []any{40, 100}}, float64(40), nil)
	backend.schemas["scroll"] = map[string]any{"properties": map[string]any{"y": map[string]any{}}}
	assertCall(map[string]any{"coordinate": []any{40, 100}}, nil, float64(100))
}

func TestBackendStartReadsLiveCapabilities(t *testing.T) {
	profile := t.TempDir()
	path := filepath.Join(profile, "cua-driver")
	if runtime.GOOS == "darwin" {
		path = filepath.Join(profile, "CuaDriver.app", "Contents", "MacOS", "cua-driver")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
	}
	manifest, err := json.Marshal(map[string]any{
		"binary_version": "0.52.0",
		"mcp_invocation": map[string]any{"command": path, "args": []string{"mcp"}},
		"subcommands": []map[string]any{
			{"name": "mcp", "args": []map[string]string{{"name": "--grant"}, {"name": "--socket"}}},
			{"name": "serve", "args": []map[string]string{{"name": "--approve-capability-manifest"}, {"name": "--capability-manifest"}, {"name": "--embedded"}, {"name": "--permission-mode"}, {"name": "--socket"}}},
			{"name": "stop", "args": []map[string]string{{"name": "--socket"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_CUA_DRIVER_CMD", path)
	mock := newMockBackend(t, func(name string, args map[string]any, _ int) mcp.CallToolRawResult {
		if name == "start_session" && args["session"] == "live-session" {
			return mcp.CallToolRawResult{StructuredContent: map[string]any{"ok": true}}
		}
		return mcp.CallToolRawResult{}
	})
	mock.session.Tools = append(mock.session.Tools, mcp.Tool{
		Name:         "click",
		InputSchema:  map[string]any{"properties": map[string]any{"element_token": map[string]any{}}},
		Capabilities: []string{"accessibility.element_tokens", "input.mouse.click"},
	})
	run := func(timeout time.Duration, driver string, args ...string) (string, int) {
		if driver == "/usr/bin/codesign" {
			if len(args) >= 3 && args[0] == "--verify" {
				return "", 0
			}
			return "Identifier=com.trycua.driver\nTeamIdentifier=4YEC26S9KF\n", 0
		}
		if driver != path {
			t.Fatalf("driver %q", driver)
		}
		if len(args) > 0 && args[len(args)-1] == "manifest" {
			return string(manifest), 0
		}
		if len(args) == 1 && args[0] == "--help" {
			return "", 0
		}
		return "", 1
	}
	manager := &Manager{backends: map[string]*Backend{}, open: func(context.Context, mcp.Server, func(string) string) (*mcp.Session, error) {
		return mock.session, nil
	}, run: run}
	backend := &Backend{
		manager: manager, profileHome: profile, settings: Settings{AllowUnsignedDriver: true},
		mode: "standard", id: "live-session", schemas: map[string]map[string]any{}, capabilities: map[string]map[string]bool{},
	}
	if err := backend.start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !backend.supportsCapability("click", "accessibility.element_tokens") || !backend.supportsCapability("click", "input.mouse.click") || backend.supportsCapability("scroll", "input.scroll.coordinates") {
		t.Fatalf("capabilities %#v", backend.capabilities)
	}
	if mock.callCount("start_session") != 1 || mock.lastCall("start_session").args["session"] != "live-session" {
		t.Fatalf("start calls %#v", mock.calls)
	}
	backend.Stop()
	if mock.callCount("end_session") != 1 || mock.lastCall("end_session").args["session"] != "live-session" {
		t.Fatalf("end calls %#v", mock.calls)
	}
	if _, err := backend.CallTool(context.Background(), "click", nil); err == nil || err.Error() != "computer_use backend is stopped" {
		t.Fatalf("post-stop call %v", err)
	}
	backend.Stop()
	if mock.callCount("end_session") != 1 {
		t.Fatalf("stop was not idempotent: %#v", mock.calls)
	}
}

func TestCaptureCacheIsPrivateAndBounded(t *testing.T) {
	profile := t.TempDir()
	if err := os.MkdirAll(filepath.Join(profile, "cache"), 0755); err != nil {
		t.Fatal(err)
	}
	raw := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	capture := Capture{Mode: "som", Base64: base64.StdEncoding.EncodeToString(raw), MIME: "image/png"}
	first := CaptureResponse(profile, "session", capture)
	if !first.Multimodal {
		t.Fatal("first frame was omitted")
	}
	response := CaptureResponse(profile, "cache-session", capture)
	if !response.Multimodal || len(response.Content) != 2 {
		t.Fatalf("response %+v", response)
	}
	path, _ := response.Meta["screenshot_path"].(string)
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("screenshot permissions %v %v", info, err)
	}
	dirInfo, _ := os.Stat(filepath.Dir(path))
	if dirInfo.Mode().Perm() != 0700 {
		t.Fatalf("cache permissions %v", dirInfo.Mode())
	}
	resetScreenshotDedup("dedup-session")
	second := CaptureResponse(profile, "dedup-session", capture)
	if !second.Multimodal {
		t.Fatal("first identical frame was not delivered")
	}
	third := CaptureResponse(profile, "dedup-session", capture)
	if third.Multimodal || !strings.Contains(third.TextSummary, "screen_unchanged") {
		t.Fatalf("dedup missing: %+v", third)
	}
}
