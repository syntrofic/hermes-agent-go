package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/syntrofic/hermes-agent-go/internal/botdesktop"
	"github.com/syntrofic/hermes-agent-go/internal/browser"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
	"github.com/syntrofic/hermes-agent-go/internal/vault"
)

const vaultTestPassword = "TESTONLY-vault-password-7"

type vaultTestDesktop struct {
	mockDesktop
	calls   []map[string]any
	origin  string
	inspect func(string) (any, bool)
}

func (d *vaultTestDesktop) DrivePreview(payload map[string]any) string {
	d.calls = append(d.calls, payload)
	action, _ := payload["action"].(string)
	if action != "vault" {
		return officialJSON(map[string]any{"success": true})
	}
	request, _ := payload["vault"].(map[string]any)
	operation := strMapValue(request["operation"])
	if operation == "open" {
		return officialJSON(map[string]any{"success": true, "target": "pinned-tab"})
	}
	if operation != "open" && strMapValue(request["target"]) != "pinned-tab" && strMapValue(request["target"]) != "renderer-target" {
		return officialJSON(map[string]any{"success": false, "error": "unknown target"})
	}
	if operation == "close" {
		return officialJSON(map[string]any{"success": true})
	}
	expression := strMapValue(request["expression"])
	var result any
	if d.inspect != nil {
		if custom, ok := d.inspect(expression); ok {
			result = custom
			return officialJSON(map[string]any{"success": true, "result": result})
		}
	}
	switch {
	case expression == "window.location.href":
		result = d.origin + "/login"
	case strings.Contains(expression, "unstamped"):
		result = map[string]any{"unstamped": true}
	case strings.Contains(expression, "reverted"):
		result = map[string]any{"landed": strings.Count(expression, `"index"`), "reverted": 0, "missing": []any{}}
	case strings.Contains(expression, "let filled = 0"):
		result = map[string]any{"filled": strings.Count(expression, `"index"`)}
	case strings.Contains(expression, "focused:"):
		result = map[string]any{"focused": 0}
	default:
		result = `[{"index":0,"formIndex":0,"type":"password","autocomplete":"current-password","name":"password"}]`
	}
	return officialJSON(map[string]any{"success": true, "result": result})
}

func vaultTestEnv(t *testing.T, origin string) (Env, *vaultTestDesktop) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	_, err := vault.StoreFor(home).AddItem("login", "Example", origin, map[string]any{
		"identifier": "tester", "identifier_type": "username", "password": vaultTestPassword,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { redact.ClearProfileVaultValues(home) })
	desktop := &vaultTestDesktop{origin: origin}
	return Env{HermesHome: home, Desktop: desktop, TaskID: "task-1"}, desktop
}

func TestBrowserVaultPreviewFillPinsTargetAndRedacts(t *testing.T) {
	env, desktop := vaultTestEnv(t, "https://login.example.test")
	items := vault.StoreFor(env.HermesHome).ListItemsForTest()
	handle := strMapValue(items[0]["id"])
	raw := BrowserVault(map[string]any{"action": "fill", "handle": handle, "target": "preview"}, env)
	if strings.Contains(raw, vaultTestPassword) || asMap(t, raw)["success"] != true {
		t.Fatalf("preview fill: %s", raw)
	}
	if len(desktop.calls) < 7 || strMapValue(desktop.calls[0]["vault"].(map[string]any)["operation"]) != "open" ||
		strMapValue(desktop.calls[len(desktop.calls)-1]["vault"].(map[string]any)["operation"]) != "close" {
		t.Fatalf("preview lifecycle: %#v", desktop.calls)
	}
	for _, call := range desktop.calls[1 : len(desktop.calls)-1] {
		request := call["vault"].(map[string]any)
		if request["target"] != "pinned-tab" || request["operation"] != "evaluate" {
			t.Fatalf("unpinned preview call: %#v", request)
		}
	}
	secretCalls := 0
	for _, call := range desktop.calls {
		expression := strMapValue(call["vault"].(map[string]any)["expression"])
		if strings.Contains(expression, vaultTestPassword) {
			secretCalls++
		}
	}
	if secretCalls < 2 {
		t.Fatal("fill and read-back did not carry the secret on the pinned page")
	}
	if got := redact.RedactPreviewJSON(env.HermesHome, `{"text":"`+vaultTestPassword+`"}`); strings.Contains(got, vaultTestPassword) {
		t.Fatalf("preview echo was not redacted: %s", got)
	}
}

func TestBrowserVaultWrongOriginNeverResolvesSecret(t *testing.T) {
	env, desktop := vaultTestEnv(t, "https://saved.example.test")
	desktop.origin = "https://wrong.example.test"
	items := vault.StoreFor(env.HermesHome).ListItemsForTest()
	raw := BrowserVault(map[string]any{"action": "fill", "handle": strMapValue(items[0]["id"]), "target": "preview"}, env)
	out := asMap(t, raw)
	if out["error_type"] != "origin_mismatch" || strings.Contains(raw, vaultTestPassword) {
		t.Fatalf("origin refusal: %s", raw)
	}
	for _, call := range desktop.calls {
		expression := strMapValue(call["vault"].(map[string]any)["expression"])
		if strings.Contains(expression, vaultTestPassword) {
			t.Fatal("wrong-origin page received the secret")
		}
	}
}

func TestBrowserVaultHumanTakeoverStopsSecretWrite(t *testing.T) {
	env, desktop := vaultTestEnv(t, "https://login.example.test")
	env.VaultCheck = func() error { return errors.New("a human holds this screen") }
	items := vault.StoreFor(env.HermesHome).ListItemsForTest()
	raw := BrowserVault(map[string]any{"action": "fill", "handle": strMapValue(items[0]["id"]), "target": "preview"}, env)
	if out := asMap(t, raw); out["error_type"] != "human_has_control" {
		t.Fatalf("takeover refusal: %s", raw)
	}
	for _, call := range desktop.calls {
		if strings.Contains(strMapValue(call["vault"].(map[string]any)["expression"]), vaultTestPassword) {
			t.Fatal("secret write continued after takeover")
		}
	}
}

type vaultTestPageBackend struct {
	origin   string
	fail     bool
	calls    []string
	evaluate func(string, bool) (any, error)
}

func (p *vaultTestPageBackend) Name() string        { return "test-plugin" }
func (p *vaultTestPageBackend) HasPage(string) bool { return true }
func (p *vaultTestPageBackend) Evaluate(_ string, expression string, secret bool) (any, error) {
	if p.evaluate != nil {
		return p.evaluate(expression, secret)
	}
	p.calls = append(p.calls, expression)
	if secret && p.fail {
		return nil, fmt.Errorf("plugin echoed expression %s", expression)
	}
	if expression == "window.location.href" {
		return p.origin + "/login", nil
	}
	if strings.Contains(expression, "reverted") {
		return `{"landed":1,"reverted":0,"missing":[]}`, nil
	}
	if strings.Contains(expression, "let filled = 0") {
		return `{"filled":1}`, nil
	}
	return `[{"index":0,"formIndex":0,"type":"password","autocomplete":"current-password","name":"password"}]`, nil
}

func TestBrowserVaultPluginUsesSecretChannelAndHidesErrors(t *testing.T) {
	env, _ := vaultTestEnv(t, "https://login.example.test")
	plugin := &vaultTestPageBackend{origin: "https://login.example.test", fail: true}
	env.VaultPageBackend = plugin
	items := vault.StoreFor(env.HermesHome).ListItemsForTest()
	raw := BrowserVault(map[string]any{"action": "fill", "handle": strMapValue(items[0]["id"]), "target": "browser"}, env)
	if strings.Contains(raw, vaultTestPassword) || !strings.Contains(raw, "could not run the vault script") {
		t.Fatalf("plugin failure leaked: %s", raw)
	}
}

type vaultTestSupervisor struct {
	mu       sync.Mutex
	session  string
	document int
	evaluate func(string) (map[string]any, error)
	insert   func(string) error
	calls    []string
	typed    []string
	focused  []string
}

type vaultTestDesktopFence struct {
	lease     botdesktop.Lease
	admitted  int
	afterRead func()
}

func (d *vaultTestDesktopFence) Lease() botdesktop.Lease {
	if d.afterRead != nil {
		d.afterRead()
		d.afterRead = nil
	}
	return d.lease
}
func (d *vaultTestDesktopFence) AssertAgentMayAct() (botdesktop.Lease, error) {
	d.admitted++
	if d.lease.Holder == botdesktop.Human {
		return d.lease, botdesktop.HumanHasControl
	}
	return d.lease, nil
}
func (d *vaultTestDesktopFence) SharesBrowser() bool { return true }

func TestBrowserVaultDesktopFenceRefusesAndDiscardsTakeover(t *testing.T) {
	env, _ := vaultTestEnv(t, "https://login.example.test")
	items := vault.StoreFor(env.HermesHome).ListItemsForTest()
	handle := strMapValue(items[0]["id"])
	fence := &vaultTestDesktopFence{lease: botdesktop.Lease{Holder: botdesktop.Agent, Epoch: 1}}
	env.VaultDesktop = fence
	fence.lease.Holder = botdesktop.Human
	raw := BrowserVault(map[string]any{"action": "fill", "handle": handle, "target": "browser"}, env)
	if out := asMap(t, raw); out["error_type"] != "human_has_control" || !strings.Contains(strMapValue(out["error"]), "captures are refused") {
		t.Fatalf("desktop takeover refusal: %s", raw)
	}
	fence.lease.Holder = botdesktop.Agent
	fence.admitted = 0
	fence.afterRead = func() { fence.lease.Epoch++ }
	raw = BrowserVault(map[string]any{"action": "fill", "handle": handle, "target": "browser"}, env)
	if out := asMap(t, raw); out["error_type"] != "human_has_control" || !strings.Contains(strMapValue(out["error"]), "result was discarded") {
		t.Fatalf("mid-operation takeover result: %s", raw)
	}
	if fence.admitted == 0 {
		t.Fatal("desktop fence never admitted the local operation")
	}
}

func (s *vaultTestSupervisor) CurrentPageSession() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.session
}
func (s *vaultTestSupervisor) Document(string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.document
}
func (s *vaultTestSupervisor) EvaluateOn(_ context.Context, session, method string, params any, _ time.Duration) (map[string]any, error) {
	expression := strMapValue(params.(map[string]any)["expression"])
	s.mu.Lock()
	s.calls = append(s.calls, session+"\x00"+method+"\x00"+expression)
	evaluate := s.evaluate
	s.mu.Unlock()
	if evaluate == nil {
		return nil, errors.New("unexpected evaluate")
	}
	result, err := evaluate(expression)
	if err != nil {
		return nil, err
	}
	encoded, _ := json.Marshal(result)
	var decoded any
	_ = json.Unmarshal(encoded, &decoded)
	if raw, ok := decoded.(string); ok {
		var parsed any
		if json.Unmarshal([]byte(raw), &parsed) == nil {
			decoded = parsed
		}
	}
	response, ok := decoded.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("test supervisor response is not an object")
	}
	if _, exists := response["type"]; !exists {
		switch response["value"].(type) {
		case bool:
			response["type"] = "boolean"
		case string:
			response["type"] = "string"
		case []any:
			response["type"] = "array"
		default:
			response["type"] = "object"
		}
	}
	return map[string]any{"result": response}, nil
}
func (s *vaultTestSupervisor) InsertText(_ context.Context, text, session string, document int, _ time.Duration) error {
	s.mu.Lock()
	s.typed = append(s.typed, session+"\x00"+text)
	insert := s.insert
	valid := session == s.session && document == s.document
	s.mu.Unlock()
	if !valid {
		return browser.ErrSessionChanged
	}
	if insert != nil {
		return insert(text)
	}
	return nil
}
func (s *vaultTestSupervisor) FocusPage(_ context.Context, origins []string, probe string, _ time.Duration) (map[string]any, error) {
	s.mu.Lock()
	s.focused = append(s.focused, strings.Join(origins, ",")+"\x00"+probe)
	session := s.session
	s.mu.Unlock()
	return map[string]any{"session_id": session}, nil
}
func (s *vaultTestSupervisor) move(session string) {
	s.mu.Lock()
	s.session = session
	s.mu.Unlock()
}
func (s *vaultTestSupervisor) scripts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.calls))
	for _, call := range s.calls {
		out = append(out, call)
	}
	return out
}

func vaultCDPTestAnswer(expression, origin string) any {
	switch {
	case expression == "window.location.href":
		return origin + "/login"
	case strings.Contains(expression, "iframe, frame, object, embed"):
		return false
	case strings.Contains(expression, "unstamped"):
		return map[string]any{"unstamped": true}
	case strings.Contains(expression, "reverted"):
		return map[string]any{"landed": strings.Count(expression, `"index"`), "reverted": 0, "missing": []any{}}
	case strings.Contains(expression, "let filled = 0"):
		return map[string]any{"filled": strings.Count(expression, `"index"`)}
	case strings.Contains(expression, "focused:"):
		return map[string]any{"focused": 0}
	case strings.Contains(expression, "refused: 'origin_changed'"):
		return map[string]any{"ok": true}
	default:
		return []any{map[string]any{"index": 0, "formIndex": 0, "type": "password", "autocomplete": "current-password", "name": "password"}}
	}
}

func vaultCDPTestPage(t *testing.T, origin string) (*vaultCDPPage, *vaultTestSupervisor) {
	t.Helper()
	env := Env{HermesHome: t.TempDir(), TaskID: "task-1"}
	supervisor := &vaultTestSupervisor{session: "S1", document: 1}
	supervisor.evaluate = func(expression string) (map[string]any, error) {
		value := vaultCDPTestAnswer(expression, origin)
		return map[string]any{"value": value}, nil
	}
	page := &vaultCDPPage{env: env, super: supervisor, session: "S1", document: 1}
	return page, supervisor
}

func TestVaultChannelPinnedToCheckedBackend(t *testing.T) {
	for _, initial := range []string{"plugin", "cdp"} {
		for _, moved := range []string{"plugin", "cdp", "plugin2"} {
			if initial == moved {
				continue
			}
			t.Run(initial+" to "+moved, func(t *testing.T) {
				cdp, supervisor := vaultCDPTestPage(t, "https://login.example.test")
				var page vaultPage = cdp
				first := &vaultTestPageBackend{origin: "https://login.example.test"}
				second := &vaultTestPageBackend{origin: "https://login.example.test"}
				current := first
				if initial == "cdp" {
					current = nil
					cdp.pageBackend = nil
					cdp.env.VaultPageForTask = func(string) VaultPageBackend { return nil }
				} else {
					page = &vaultPluginPage{env: Env{HermesHome: t.TempDir(), TaskID: "task-1"}, backend: first}
				}
				if pluginPage, ok := page.(*vaultPluginPage); ok {
					pluginPage.env.VaultPageForTask = func(string) VaultPageBackend { return current }
				} else {
					page.(*vaultCDPPage).env.VaultPageForTask = func(string) VaultPageBackend { return nil }
				}
				first.calls = nil
				second.calls = nil
				if _, err := page.evaluate("window.location.href", false); err != nil {
					t.Fatalf("initial channel evaluate: %v", err)
				}
				if moved == "cdp" {
					current = nil
				} else if moved == "plugin2" {
					current = second
				} else {
					current = first
				}
				if pluginPage, ok := page.(*vaultPluginPage); ok {
					pluginPage.env.VaultPageForTask = func(string) VaultPageBackend { return current }
				} else {
					page.(*vaultCDPPage).env.VaultPageForTask = func(string) VaultPageBackend { return current }
				}
				if _, err := page.evaluate("window.location.href", false); vaultErrorType(err) != "supervisor_required" {
					t.Fatalf("channel change error = %v", err)
				}
				wantPlugin, wantCDP := 0, 0
				if initial == "plugin" {
					wantPlugin = 1
				} else {
					wantCDP = 1
				}
				if len(first.calls) != wantPlugin || len(second.calls) != 0 || len(supervisor.scripts()) != wantCDP {
					t.Fatalf("scripts crossed channels: plugin1=%d plugin2=%d cdp=%d", len(first.calls), len(second.calls), len(supervisor.scripts()))
				}
			})
		}
	}
}

func TestVaultSecretWriteAfterChannelMoveIsNotReadBackElsewhere(t *testing.T) {
	page, _ := vaultCDPTestPage(t, "https://login.example.test")
	first := &vaultTestPageBackend{origin: "https://login.example.test"}
	second := &vaultTestPageBackend{origin: "https://login.example.test"}
	current := first
	page.env.VaultPageForTask = func(string) VaultPageBackend { return current }
	pageBackend := &vaultPluginPage{env: page.env, backend: first}
	first.evaluate = func(expression string, secret bool) (any, error) {
		first.calls = append(first.calls, expression)
		pageBackend.env.VaultPageForTask = func(string) VaultPageBackend { return current }
		if secret {
			current = second
		}
		value := vaultCDPTestAnswer(expression, "https://login.example.test")
		encoded, _ := json.Marshal(value)
		return string(encoded), nil
	}
	fills := []vault.VaultFill{{Index: 0, Token: "current-password", Value: vaultTestPassword}}
	if refusal := vaultWrite(pageBackend, fills, "https://login.example.test", "nonce"); vaultErrorType(parseVaultError(refusal)) != "supervisor_required" {
		t.Fatalf("write refusal = %s", refusal)
	}
	before := len(second.calls)
	if refusal := vaultReadBack(pageBackend, fills, "https://login.example.test", "nonce", page.env.HermesHome); vaultErrorType(parseVaultError(refusal)) != "supervisor_required" {
		t.Fatalf("read-back refusal = %s", refusal)
	}
	pageBackend.evaluate(vault.BuildUnstampJS("nonce"), false)
	if len(second.calls) != before || len(first.calls) != 1 {
		t.Fatalf("post-write scripts crossed channels: first=%d second=%d", len(first.calls), len(second.calls))
	}
}

func parseVaultError(raw string) error {
	value, _ := parseVaultJSON(raw).(map[string]any)
	if value["error_type"] == nil {
		return errors.New(strMapValue(value["error"]))
	}
	return vaultPageFailure(strMapValue(value["error_type"]), strMapValue(value["error"]))
}

func TestVaultFrameProbeFallsBackToJS(t *testing.T) {
	page, supervisor := vaultCDPTestPage(t, "https://login.example.test")
	realEvaluate := supervisor.evaluate
	supervisor.evaluate = func(expression string) (map[string]any, error) {
		if strings.Contains(expression, "const elements = []") {

			return map[string]any{"value": []any{map[string]any{"index": 0, "formIndex": 0, "type": "email", "autocomplete": "username", "name": "email"}, map[string]any{"index": 1, "formIndex": 0, "type": "password", "autocomplete": "current-password", "name": "password"}}}, nil
		}
		if strings.Contains(expression, "iframe, frame, object, embed") {
			return map[string]any{"value": true}, nil
		}
		if strings.Contains(expression, "let filled = 0") {
			return map[string]any{"value": map[string]any{"filled": 1}}, nil
		}
		return realEvaluate(expression)
	}
	nonce := "frame-test"
	raw, failure := vaultInspect(page, nonce)
	if failure != "" {
		t.Fatalf("inspect failed: %s", failure)
	}
	_, classified := vaultClassify(raw, "login")
	fills := vault.SelectPasswordFill(classified, vaultTestPassword)
	if len(fills) != 1 {
		t.Fatalf("password fills = %#v", fills)
	}
	fills = append(fills, vault.VaultFill{Index: 0, Token: "username", Value: "tester"})
	value, err := page.evaluate(vault.BuildFrameProbeJS(), false)
	if err != nil || value != true {
		t.Fatalf("frame probe = %#v, %v", value, err)
	}
	if refusal := vaultWrite(page, fills, "https://login.example.test", nonce); refusal != "" {
		t.Fatalf("JS fallback = %s", refusal)
	}
	if len(supervisor.typed) != 0 {
		t.Fatalf("framed page received trusted input: %#v", supervisor.typed)
	}
	if refusal := vaultReadBack(page, fills, "https://login.example.test", nonce, page.env.HermesHome); refusal != "" {
		t.Fatalf("read-back = %s", refusal)
	}
}

func TestVaultEnterCodeUnknownHandlePrompts(t *testing.T) {
	page, supervisor := vaultCDPTestPage(t, "https://login.example.test")
	env := page.env
	realEvaluate := supervisor.evaluate
	supervisor.evaluate = func(expression string) (map[string]any, error) {
		if strings.Contains(expression, "elements.forEach") {
			return map[string]any{"value": []any{map[string]any{"index": 0, "formIndex": 0, "type": "text", "autocomplete": "one-time-code", "name": "otp"}}}, nil
		}
		return realEvaluate(expression)
	}
	env.VaultPrompt = func(method string, params map[string]any) (map[string]any, bool) {
		if method != "vault.code" {
			t.Fatalf("prompt = %s", method)
		}
		return map[string]any{"code": "246810"}, true
	}
	raw := browserVaultEnterCode("vault_missing", page, env)
	out := asMap(t, raw)
	if out["success"] != true || out["source"] != "user" || strings.Contains(raw, "246810") {
		t.Fatalf("unknown handle result = %s", raw)
	}
}

type vaultCountingBackend struct {
	metaCalls    int
	secretCalls  int
	otpCalls     int
	afterResolve func()
}

func (b *vaultCountingBackend) Name() string { return "test-manager" }
func (b *vaultCountingBackend) GetMeta(handle string) (map[string]any, error) {
	b.metaCalls++
	return map[string]any{
		"id": handle, "kind": "login", "label": "Example", "origin": "https://login.example.test",
		"identifier": "tester", "identifier_type": "username", "allowed_origins": []string{"https://login.example.test"},
		"has_otp": true,
	}, nil
}
func (b *vaultCountingBackend) ResolveSecret(handle string) (map[string]string, error) {
	b.secretCalls++
	if b.afterResolve != nil {
		b.afterResolve()
	}
	return map[string]string{"password": vaultTestPassword, "otp_secret": "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"}, nil
}
func (b *vaultCountingBackend) ResolveOTP(handle string) (string, error) {
	b.otpCalls++
	return "123456", nil
}

type vaultCountingSnapshotBackend struct {
	*vaultCountingBackend
	meta map[string]any
}

func (b vaultCountingSnapshotBackend) GetMeta(string) (map[string]any, error) {
	if b.meta == nil {
		b.meta, _ = b.vaultCountingBackend.GetMeta("op:item")
	}
	return b.meta, nil
}

func TestVaultFillUsesOneFrozenMetadataAndSecretSnapshot(t *testing.T) {
	backend := &vaultCountingBackend{metaCalls: 1}
	backend.afterResolve = func() { backend.metaCalls = 0 }
	meta, _ := backend.GetMeta("op:item")
	snapshot := vaultCountingSnapshotBackend{vaultCountingBackend: backend, meta: meta}
	backend.metaCalls = 1
	page, _ := vaultCDPTestPage(t, "https://login.example.test")
	origin, meta, refusal := vaultBoundPageWithBackend(page, "op:item", snapshot, "")
	if refusal != "" {
		t.Fatalf("bound page = %s", refusal)
	}
	backend.metaCalls = 0
	raw := vaultFillResolved(page, page.env, "op:item", origin, meta, snapshot, true)
	if out := asMap(t, raw); out["success"] != true || backend.secretCalls != 1 || backend.metaCalls != 0 {
		t.Fatalf("snapshot fill = %s, meta=%d secret=%d", raw, backend.metaCalls, backend.secretCalls)
	}
}

func TestVaultEnterCodeUsesOneFrozenMetadataAndOTPSnapshot(t *testing.T) {
	backend := &vaultCountingBackend{}
	meta, _ := backend.GetMeta("op:item")
	snapshot := vaultCountingSnapshotBackend{vaultCountingBackend: backend, meta: meta}
	backend.otpCalls = 0
	page, supervisor := vaultCDPTestPage(t, "https://login.example.test")
	realEvaluate := supervisor.evaluate
	supervisor.evaluate = func(expression string) (map[string]any, error) {
		if strings.Contains(expression, "elements.forEach") {
			return map[string]any{"value": []any{map[string]any{"index": 0, "formIndex": 0, "type": "text", "autocomplete": "one-time-code", "name": "otp"}}}, nil
		}
		return realEvaluate(expression)
	}
	env := page.env
	env.VaultPrompt = func(method string, params map[string]any) (map[string]any, bool) {
		t.Fatalf("automatic OTP unexpectedly prompted: %s", method)
		return nil, false
	}
	raw := browserVaultEnterCodeWithBackend("op:item", snapshot, page, env)
	if out := asMap(t, raw); out["success"] != true || out["source"] != "test-manager" || backend.metaCalls != 1 || backend.otpCalls != 1 {
		t.Fatalf("snapshot OTP = %s, meta=%d otp=%d", raw, backend.metaCalls, backend.otpCalls)
	}
	if strings.Contains(raw, "123456") {
		t.Fatalf("OTP leaked in result: %s", raw)
	}
}

func TestBrowserVaultListAcrossProfiles(t *testing.T) {
	first, _ := vaultTestEnv(t, "https://one.example.test")
	second := t.TempDir()
	if _, err := vault.StoreFor(second).AddItem("login", "Other", "https://two.example.test", map[string]any{
		"identifier": "other", "identifier_type": "username", "password": "TESTONLY-other",
	}); err != nil {
		t.Fatal(err)
	}
	if raw := BrowserVault(map[string]any{"action": "list"}, first); strings.Contains(raw, "Other") || strings.Contains(raw, vaultTestPassword) {
		t.Fatalf("profile list leaked: %s", raw)
	}
	if raw := BrowserVault(map[string]any{"action": "list"}, Env{HermesHome: second}); !strings.Contains(raw, "Other") {
		t.Fatalf("second profile missing: %s", raw)
	}
}

func TestVaultPreviewFillResultProjection(t *testing.T) {
	env, desktop := vaultTestEnv(t, "https://login.example.test")
	items := vault.StoreFor(env.HermesHome).ListItemsForTest()
	result := VaultPreviewFill(strMapValue(items[0]["id"]), "renderer-target", env)
	if result["success"] != true || result["origin"] != "https://login.example.test" {
		t.Fatalf("projected result: %#v", result)
	}
	if _, leaked := result["next"]; leaked {
		t.Fatalf("RPC result included tool guidance: %#v", result)
	}
	for _, call := range desktop.calls {
		request := call["vault"].(map[string]any)
		if request["operation"] == "open" || request["operation"] == "close" || request["operation"] != "evaluate" || request["target"] != "renderer-target" {
			t.Fatalf("renderer target was changed: %#v", request)
		}
	}
	encoded, _ := json.Marshal(result)
	if strings.Contains(string(encoded), vaultTestPassword) {
		t.Fatal("RPC result leaked password")
	}
}

func TestVaultPreviewFillProjectionDropsPageEchoedSecrets(t *testing.T) {
	env, desktop := vaultTestEnv(t, "https://login.example.test")
	desktop.inspect = func(expression string) (any, bool) {
		if strings.Contains(expression, "unstamped") {
			return map[string]any{"password": vaultTestPassword, "secret": vaultTestPassword}, true
		}
		return nil, false
	}
	items := vault.StoreFor(env.HermesHome).ListItemsForTest()
	result := VaultPreviewFill(strMapValue(items[0]["id"]), "renderer-target", env)
	encoded, _ := json.Marshal(result)
	if result["success"] != true || strings.Contains(string(encoded), vaultTestPassword) {
		t.Fatalf("projection exposed page data: %#v", result)
	}
	for _, key := range []string{"password", "secret", "value", "result"} {
		if _, exists := result[key]; exists {
			t.Fatalf("projection included raw page field %q: %#v", key, result)
		}
	}
}

const (
	vaultTestCardNumber = "4111111111111111"
	vaultTestCardCVC    = "987"
)

func addVaultTestPayment(t *testing.T, env Env) string {
	t.Helper()
	meta, err := vault.StoreFor(env.HermesHome).AddItem("payment", "Everyday card", "https://checkout.example.test", map[string]any{
		"card_number": vaultTestCardNumber,
		"exp_month":   "12",
		"exp_year":    "2034",
		"cvc":         vaultTestCardCVC,
	})
	if err != nil {
		t.Fatal(err)
	}
	return strMapValue(meta["id"])
}

func vaultTestCheckoutDesktop(env *Env, desktop *vaultTestDesktop) {
	desktop.origin = "https://checkout.example.test"
	desktop.inspect = func(expression string) (any, bool) {
		switch {
		case expression == "window.location.href":
			return "https://checkout.example.test/pay", true
		case strings.Contains(expression, "const elements = []"):
			return []any{
				map[string]any{"index": 0, "formIndex": 0, "type": "text", "autocomplete": "cc-number", "name": "cardNumber", "label": "Card number"},
				map[string]any{"index": 1, "formIndex": 0, "type": "password", "autocomplete": "cc-csc", "name": "cvc", "label": "Security code"},
			}, true
		}
		return nil, false
	}
	env.Desktop = desktop
}

func TestBrowserVaultPaymentApprovalGuardsSecrets(t *testing.T) {
	for _, decline := range []bool{false, true} {
		name := "accepted"
		if decline {
			name = "declined"
		}
		t.Run(name, func(t *testing.T) {
			env, desktop := vaultTestEnv(t, "https://login.example.test")
			handle := addVaultTestPayment(t, env)
			vaultTestCheckoutDesktop(&env, desktop)
			approvals := 0
			env.VaultApproval = func(title, description string) (bool, bool) {
				approvals++
				if title != "Fill payment card 'Everyday card' on https://checkout.example.test" {
					t.Fatalf("approval title = %q", title)
				}
				for _, fragment := range []string{"card number and CVC never enter the conversation", "Approve only if you intend to pay here"} {
					if !strings.Contains(description, fragment) {
						t.Fatalf("approval description omitted %q: %q", fragment, description)
					}
				}
				if strings.Contains(title+description, vaultTestCardNumber) || strings.Contains(title+description, vaultTestCardCVC) {
					t.Fatal("approval exposed card secrets")
				}
				return true, !decline
			}
			raw := BrowserVault(map[string]any{"action": "fill", "handle": handle, "target": "preview"}, env)
			out := asMap(t, raw)
			if approvals != 1 {
				t.Fatalf("approval count = %d: %s", approvals, raw)
			}
			if strings.Contains(raw, vaultTestCardNumber) || strings.Contains(raw, vaultTestCardCVC) {
				t.Fatalf("tool result leaked card secrets: %s", raw)
			}
			secretExpressions := 0
			for _, call := range desktop.calls {
				request := call["vault"].(map[string]any)
				expression := strMapValue(request["expression"])
				containsSecret := strings.Contains(expression, vaultTestCardNumber) || strings.Contains(expression, vaultTestCardCVC)
				if containsSecret {
					secretExpressions++
				}
			}
			if decline {
				if out["success"] != false || out["error_type"] != "payment_declined" {
					t.Fatalf("declined payment result: %s", raw)
				}
				if secretExpressions != 0 {
					t.Fatalf("declined payment sent %d secret-bearing expressions", secretExpressions)
				}
				return
			}
			if out["success"] != true || out["filled_fields"] != float64(2) || secretExpressions < 3 {
				t.Fatalf("approved payment result: %s, secret expressions=%d", raw, secretExpressions)
			}
			fields, _ := out["fields"].([]any)
			joined := fmt.Sprint(fields)
			if !strings.Contains(joined, "cc-number") || !strings.Contains(joined, "cc-csc") {
				t.Fatalf("payment fields were not reported safely: %s", raw)
			}
		})
	}
}

func TestVaultFillDrivenTargetIsolatesSameOriginTabs(t *testing.T) {
	env, _ := vaultTestEnv(t, "https://login.example.test")
	items := vault.StoreFor(env.HermesHome).ListItemsForTest()
	handle := strMapValue(items[0]["id"])
	var mu sync.Mutex
	attached := []string{}
	pageCalls := []string{}
	typed := []string{}
	passwordEvaluations := 0
	reply := func(conn *websocket.Conn, req map[string]any) {
		method := strMapValue(req["method"])
		session := strMapValue(req["sessionId"])
		var result any = map[string]any{}
		switch method {
		case "Target.attachToTarget":
			target := strMapValue(req["params"].(map[string]any)["targetId"])
			result = map[string]any{"sessionId": "S-" + target}
			mu.Lock()
			attached = append(attached, target)
			mu.Unlock()
		case "Runtime.evaluate":
			expression := strMapValue(req["params"].(map[string]any)["expression"])
			mu.Lock()
			pageCalls = append(pageCalls, session+"\x00"+method+"\x00"+expression)
			if strings.Contains(expression, vaultTestPassword) {
				passwordEvaluations++
			}
			mu.Unlock()
			value := vaultCDPTestAnswer(expression, "https://login.example.test")
			rawReply := map[string]any{"result": map[string]any{"type": "object", "value": value}}
			if strings.Contains(expression, "const elements = []") {
				value = []any{
					map[string]any{"index": 0, "formIndex": 0, "type": "text", "autocomplete": "username", "name": "username"},
					map[string]any{"index": 1, "formIndex": 0, "type": "password", "autocomplete": "current-password", "name": "password"},
				}
				rawReply = map[string]any{"result": map[string]any{"type": "object", "value": value}}
			}
			result = rawReply
		case "Input.insertText":
			text := strMapValue(req["params"].(map[string]any)["text"])
			mu.Lock()
			pageCalls = append(pageCalls, session+"\x00"+method+"\x00"+text)
			typed = append(typed, session+"\x00"+text)
			mu.Unlock()
		}
		_ = conn.Write(context.Background(), websocket.MessageText, mustBrowserJSON(map[string]any{"id": req["id"], "result": result}))
	}
	browserToolCDP(t, env, []map[string]any{
		{"targetId": "T-other", "type": "page", "url": "https://login.example.test/other", "title": "Other login"},
		{"targetId": "T-own", "type": "page", "url": "https://login.example.test/login", "title": "Own login"},
	}, reply)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	supervisor, err := browser.DefaultManager.EnsureSupervisor(ctx, env.HermesHome, env.TaskID, browser.DefaultManager.Raw(env.HermesHome))
	if err != nil {
		t.Fatal(err)
	}
	env.VaultDesktop = nil
	t.Cleanup(supervisor.Stop)
	supervisor.SetDrivenTarget("T-own")
	raw := BrowserVault(map[string]any{"action": "fill", "handle": handle, "target": "browser"}, env)
	out := asMap(t, raw)
	if out["success"] != true || strings.Contains(raw, vaultTestPassword) {
		mu.Lock()
		t.Fatalf("driven-target fill: %s, attached=%v calls=%v", raw, attached, pageCalls)
	}
	if got := supervisor.CurrentPageTarget(); got != "T-own" {
		t.Fatalf("supervisor target = %q, attached=%v", got, attached)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(attached) == 0 || attached[0] != "T-other" || attached[len(attached)-1] != "T-own" {
		t.Fatalf("attachment order = %v", attached)
	}
	for _, target := range attached {
		if target != "T-other" && target != "T-own" {
			t.Fatalf("unexpected attached target %q", target)
		}
	}
	if len(pageCalls) == 0 {
		t.Fatal("CDP received no vault page calls")
	}
	for _, call := range pageCalls {
		if !strings.HasPrefix(call, "S-T-own\x00") {
			if strings.Contains(call, "__hermesDialogBridgeInstalled") {
				continue
			}
			t.Fatalf("vault call reached a different tab: %q", call)
		}
	}
	foundIdentifier := false
	for _, call := range typed {
		if strings.HasSuffix(call, "\x00tester") {
			foundIdentifier = true
		}
	}
	if !foundIdentifier || passwordEvaluations == 0 {
		t.Fatalf("driven tab did not complete fill and read-back: typed=%v password evaluations=%d", typed, passwordEvaluations)
	}
}

func TestVaultFillDrivenTargetOriginProbe(t *testing.T) {
	env, _ := vaultTestEnv(t, "https://login.example.test")
	var mu sync.Mutex
	replies := 0
	browserToolCDP(t, env, []map[string]any{
		{"targetId": "T-other", "type": "page", "url": "https://login.example.test/other"},
		{"targetId": "T-own", "type": "page", "url": "https://login.example.test/login"},
	}, func(conn *websocket.Conn, req map[string]any) {
		method := strMapValue(req["method"])
		var result any = map[string]any{}
		if method == "Target.attachToTarget" {
			result = map[string]any{"sessionId": "S-" + strMapValue(req["params"].(map[string]any)["targetId"])}
		}
		if method == "Runtime.evaluate" && strMapValue(req["sessionId"]) == "S-T-own" && strMapValue(req["params"].(map[string]any)["expression"]) == "window.location.href" {
			mu.Lock()
			replies++
			result = map[string]any{"result": map[string]any{"type": "string", "value": "https://login.example.test/login"}}
			mu.Unlock()
		}
		_ = conn.Write(context.Background(), websocket.MessageText, mustBrowserJSON(map[string]any{"id": req["id"], "result": result}))
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	supervisor, err := browser.DefaultManager.EnsureSupervisor(ctx, env.HermesHome, env.TaskID, browser.DefaultManager.Raw(env.HermesHome))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(supervisor.Stop)
	supervisor.SetDrivenTarget("T-own")
	if _, err := supervisor.FocusPage(ctx, []string{"https://login.example.test"}, "", time.Second); err != nil {
		t.Fatal(err)
	}
	session := supervisor.CurrentPageSession()
	page := &vaultCDPPage{env: env, super: supervisor, session: session, document: supervisor.Document(session)}
	origin, err := vaultCurrentOrigin(page)
	mu.Lock()
	defer mu.Unlock()
	if err != nil || origin != "https://login.example.test" || replies != 1 {
		t.Fatalf("origin=%q err=%v replies=%d", origin, err, replies)
	}
}
