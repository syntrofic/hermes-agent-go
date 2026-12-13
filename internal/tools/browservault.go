package tools

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/botdesktop"
	"github.com/syntrofic/hermes-agent-go/internal/browser"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
	"github.com/syntrofic/hermes-agent-go/internal/vault"
)

const (
	vaultMovedError      = "The browser moved to another tab or is reconnecting since the page origin was checked. Nothing was written; retry in a moment."
	vaultPreviewFallback = "The in-app browser page could not complete the secure vault operation. Keep this chat and its login page open in an updated Hermes Desktop, then retry."
)

// VaultPreviewUnavailable is the fixed Desktop RPC refusal, shared by the
// gateway and the browser tool.
const VaultPreviewUnavailable = vaultPreviewFallback

type vaultPage interface {
	evaluate(expression string, secret bool) (any, error)
	insertText(text string, document int) error
	close()
}

type vaultFailureError struct {
	kind    string
	message string
}

func (e *vaultFailureError) Error() string { return e.message }

func vaultPageFailure(kind, message string) error {
	return &vaultFailureError{kind: kind, message: message}
}

func vaultErrorType(err error) string {
	var failure *vaultFailureError
	if errors.As(err, &failure) {
		return failure.kind
	}
	return ""
}

func vaultErrorResult(err error) string {
	if err == nil {
		return ""
	}
	if kind := vaultErrorType(err); kind != "" {
		return vaultTypedFailure(kind, err.Error())
	}
	return vaultFailure(err.Error())
}

// VaultPageBackend is the plugin browser seam. Implementations receive the
// secret-bearing expression directly and must not expose it in errors.
type VaultPageBackend interface {
	Name() string
	HasPage(taskID string) bool
	Evaluate(taskID, expression string, secret bool) (any, error)
}

type vaultBackend interface {
	Name() string
	GetMeta(handle string) (map[string]any, error)
	ResolveSecret(handle string) (map[string]string, error)
	ResolveOTP(handle string) (string, error)
}

type vaultBackendSnapshotter interface {
	SnapshotForFill(handle string) (vaultBackend, error)
}

// vaultSupervisor is the page-session portion of browser.Supervisor used by
// vault operations. The session stays pinned even if another tool focuses a
// different tab or the supervisor reconnects.
type vaultSupervisor interface {
	CurrentPageSession() string
	Document(string) int
	EvaluateOn(context.Context, string, string, any, time.Duration) (map[string]any, error)
	InsertText(context.Context, string, string, int, time.Duration) error
	FocusPage(context.Context, []string, string, time.Duration) (map[string]any, error)
}

type vaultDesktopFence interface {
	Lease() botdesktop.Lease
	AssertAgentMayAct() (botdesktop.Lease, error)
	SharesBrowser() bool
}

type localVaultBackend struct{ profile string }

func (b localVaultBackend) Name() string { return "local" }

type managerVaultBackend struct{ manager *vault.LoginBackend }

func (b managerVaultBackend) Name() string { return b.manager.NameValue() }
func (b managerVaultBackend) GetMeta(handle string) (map[string]any, error) {
	return b.manager.GetMeta(handle)
}
func (b managerVaultBackend) ResolveSecret(handle string) (map[string]string, error) {
	return b.manager.ResolveSecret(handle)
}
func (b managerVaultBackend) ResolveOTP(handle string) (string, error) {
	return b.manager.ResolveOTP(handle)
}

type vaultSnapshotBackend struct {
	vaultBackend
	snapshot *vault.LoginSnapshot
}

func (b vaultSnapshotBackend) GetMeta(string) (map[string]any, error) {
	meta := b.snapshot.Meta()
	if meta == nil {
		return nil, vault.ErrNotFound
	}
	return meta, nil
}

func (b vaultSnapshotBackend) ResolveSecret(string) (map[string]string, error) {
	return b.snapshot.ResolveSecret()
}

func (b vaultSnapshotBackend) ResolveOTP(string) (string, error) {
	return b.snapshot.ResolveOTP()
}

func (b vaultSnapshotBackend) SnapshotForFill(handle string) (vaultBackend, error) {
	if b.snapshot.Meta() == nil || strMapValue(b.snapshot.Meta()["id"]) != handle {
		return nil, vault.ErrNotFound
	}
	return b, nil
}

func (b localVaultBackend) list() ([]any, error) {
	items, err := StoreForProfile(b.profile).ListItems()
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(items))
	for _, item := range items {
		item["backend"] = "local"
		out = append(out, item)
	}
	return out, nil
}
func (b localVaultBackend) GetMeta(handle string) (map[string]any, error) {
	meta, err := StoreForProfile(b.profile).GetMeta(handle)
	if err == nil && meta == nil {
		return nil, vault.ErrNotFound
	}
	return meta, err
}
func (b localVaultBackend) ResolveSecret(handle string) (map[string]string, error) {
	return StoreForProfile(b.profile).ResolveSecret(handle)
}
func (b localVaultBackend) ResolveOTP(handle string) (string, error) {
	secret, err := StoreForProfile(b.profile).ResolveSecret(handle)
	if err != nil {
		return "", err
	}
	defer clear(secret)
	seed := secret["otp_secret"]
	if seed == "" {
		return "", nil
	}
	return vault.TOTPNow(seed, time.Now())
}

func StoreForProfile(profile string) *vault.Store { return vault.StoreFor(profile) }

func vaultBackendFor(env Env, handle string) vaultBackend {
	profile := browser.ProfileKey(env.HermesHome)
	if strings.HasPrefix(handle, "vault_") {
		return localVaultBackend{profile: profile}
	}
	if backend := vault.BackendForHandle(profile, handle); backend != nil {
		return managerVaultBackend{manager: backend}
	}
	return nil
}

func vaultPageBackend(env Env) VaultPageBackend {
	if env.VaultPageForTask != nil {
		if page := env.VaultPageForTask(vaultTask(env)); page != nil && page.HasPage(vaultTask(env)) {
			return page
		}
		return nil
	}
	if env.VaultPageBackend != nil && env.VaultPageBackend.HasPage(vaultTask(env)) {
		return env.VaultPageBackend
	}
	return nil
}

type vaultPluginPage struct {
	env     Env
	backend VaultPageBackend
}

func (p *vaultPluginPage) evaluate(expression string, secret bool) (any, error) {
	if !sameVaultPageBackend(vaultPageBackend(p.env), p.backend) {
		return nil, vaultPageFailure("supervisor_required", vaultMovedError)
	}
	if secret {
		if err := vaultLeaseError(p.env); err != nil {
			return nil, err
		}
		expression = "(() => { try { return (" + expression + "); } catch (_) { return { __proto__: null, hermes_vault_eval_failed: true }; } })()"
	}
	value, err := p.backend.Evaluate(vaultTask(p.env), expression, secret)
	if !sameVaultPageBackend(vaultPageBackend(p.env), p.backend) {
		return nil, vaultPageFailure("supervisor_required", vaultMovedError)
	}
	if secret {
		if refusal := vaultLeaseRefusal(p.env); refusal != "" {
			return nil, vaultPageFailure("human_has_control", botdesktop.HumanHasControl.Error())
		}
		if err != nil {
			return nil, errors.New("The browser could not run the vault script.")
		}
		if object, ok := parseVaultJSON(value).(map[string]any); ok && object["hermes_vault_eval_failed"] == true {
			return nil, errors.New("The browser could not run the vault script.")
		}
	} else if err != nil {
		return nil, errors.New(redact.Force(err.Error()))
	}
	return parseVaultJSON(value), nil
}
func (p *vaultPluginPage) insertText(string, int) error {
	return errors.New("trusted input is unavailable on this browser backend")
}
func (p *vaultPluginPage) close() {}

func vaultLeaseRefusal(env Env) string {
	if err := vaultLeaseError(env); err != nil {
		return vaultTypedFailure("human_has_control", err.Error())
	}
	return ""
}

func vaultLeaseError(env Env) error {
	if desktop := vaultDesktopFor(env); desktop != nil {
		if _, err := desktop.AssertAgentMayAct(); err != nil {
			return err
		}
	}
	if env.VaultCheck == nil {
		return nil
	}
	if err := env.VaultCheck(); err != nil {
		return vaultPageFailure("human_has_control", err.Error())
	}
	return nil
}

func vaultDesktopFor(env Env) vaultDesktopFence {
	if env.VaultDisableDesktopFence || browser.DefaultManager.Raw(env.HermesHome) != "" {
		return nil
	}
	if env.VaultDesktop != nil {
		if !env.VaultDesktop.SharesBrowser() {
			return nil
		}
		return env.VaultDesktop
	}
	desktop := botdesktop.New(browser.ProfileKey(env.HermesHome))
	if !desktop.SharesBrowser() {
		return nil
	}
	return desktop
}

func vaultRunFenced(env Env, run func() string) string {
	if env.VaultAdmit != nil {
		if err := env.VaultAdmit(); err != nil {
			return vaultTypedFailure("human_has_control", err.Error())
		}
	}
	desktop := vaultDesktopFor(env)
	if err := vaultLeaseError(env); err != nil {
		return vaultTypedFailure("human_has_control", err.Error())
	}
	if desktop == nil {
		return run()
	}
	admitted, err := desktop.AssertAgentMayAct()
	if err != nil {
		return vaultTypedFailure("human_has_control", err.Error())
	}
	result := run()
	if desktop.Lease().Epoch != admitted.Epoch {
		return vaultTypedFailure("human_has_control", "A human took over the bot's screen while this browser command ran; its result was discarded. Tell the user what you need; retry once they hand back.")
	}
	return result
}

type vaultCDPPage struct {
	env         Env
	super       vaultSupervisor
	session     string
	document    int
	pageBackend VaultPageBackend
}

func (p *vaultCDPPage) evaluate(expression string, secret bool) (any, error) {
	if !sameVaultPageBackend(vaultPageBackend(p.env), p.pageBackend) {
		return nil, vaultPageFailure("supervisor_required", vaultMovedError)
	}
	if secret {
		if err := vaultLeaseError(p.env); err != nil {
			return nil, err
		}
	}
	if p.super.CurrentPageSession() != p.session {
		return nil, vaultPageFailure("supervisor_required", vaultMovedError)
	}
	if secret {
		expression = "(() => { try { return (" + expression + "); } catch (_) { return { __proto__: null, hermes_vault_eval_failed: true }; } })()"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result, err := p.super.EvaluateOn(ctx, p.session, "Runtime.evaluate", map[string]any{
		"expression": expression, "returnByValue": true, "awaitPromise": false, "userGesture": true,
	}, 8*time.Second)
	if p.super.CurrentPageSession() != p.session {
		return nil, vaultPageFailure("supervisor_required", vaultMovedError)
	}
	if !sameVaultPageBackend(vaultPageBackend(p.env), p.pageBackend) {
		return nil, vaultPageFailure("supervisor_required", vaultMovedError)
	}
	if secret {
		if refusal := vaultLeaseRefusal(p.env); refusal != "" {
			return nil, vaultPageFailure("human_has_control", botdesktop.HumanHasControl.Error())
		}
	}
	p.document = p.super.Document(p.session)
	if err != nil {
		if secret {
			return nil, errors.New("The browser could not run the vault script.")
		}
		return nil, errors.New(redact.Force(err.Error()))
	}
	remote, _ := result["result"].(map[string]any)
	if _, ok := result["exceptionDetails"].(map[string]any); ok {
		if secret {
			return nil, errors.New("The browser could not run the vault script.")
		}
		return nil, errors.New("The browser could not inspect the page.")
	}
	value := remote
	if secret && value["type"] == "object" {
		if object, ok := value["value"].(map[string]any); ok && object["hermes_vault_eval_failed"] == true {
			return nil, errors.New("The browser could not run the vault script.")
		}
	}
	out := value["value"]
	if out == nil {
		out = value["description"]
	}
	return parseVaultJSON(out), nil
}

func (p *vaultCDPPage) insertText(text string, document int) error {
	if !sameVaultPageBackend(vaultPageBackend(p.env), p.pageBackend) {
		return vaultPageFailure("supervisor_required", vaultMovedError)
	}
	if err := vaultLeaseError(p.env); err != nil {
		return err
	}
	if document != p.document {
		return browser.ErrDocumentChanged
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := p.super.InsertText(ctx, text, p.session, document, 4*time.Second)
	if p.super.CurrentPageSession() != p.session || !sameVaultPageBackend(vaultPageBackend(p.env), p.pageBackend) {
		return vaultPageFailure("supervisor_required", vaultMovedError)
	}
	if err != nil {
		return err
	}
	if refusal := vaultLeaseRefusal(p.env); refusal != "" {
		return vaultPageFailure("human_has_control", botdesktop.HumanHasControl.Error())
	}
	return nil
}

func sameVaultPageBackend(current, checked VaultPageBackend) bool {
	if current == nil || checked == nil {
		return current == nil && checked == nil
	}
	// Backend implementations are normally pointers. Compare their identity
	// without assuming every implementation is comparable.
	a, b := reflect.ValueOf(current), reflect.ValueOf(checked)
	if a.Type() != b.Type() {
		return false
	}
	if a.Kind() == reflect.Pointer || a.Kind() == reflect.Map || a.Kind() == reflect.Func || a.Kind() == reflect.Slice || a.Kind() == reflect.Interface || a.Kind() == reflect.Chan {
		return a.Pointer() == b.Pointer()
	}
	if a.Comparable() {
		return a.Interface() == b.Interface()
	}
	return false
}

func (p *vaultCDPPage) close() {}

type vaultPreviewPage struct {
	env    Env
	target string
}

func (p *vaultPreviewPage) request(operation string, params map[string]any) (map[string]any, bool) {
	if p.env.Desktop == nil {
		return nil, false
	}
	vaultArgs := map[string]any{"operation": operation}
	for key, value := range params {
		vaultArgs[key] = value
	}
	raw := p.env.Desktop.DrivePreview(map[string]any{"action": "vault", "vault": vaultArgs})
	var result map[string]any
	if json.Unmarshal([]byte(raw), &result) != nil || result["success"] != true {
		return nil, false
	}
	return result, true
}

func (p *vaultPreviewPage) evaluate(expression string, secret bool) (any, error) {
	if secret {
		if err := vaultLeaseError(p.env); err != nil {
			return nil, err
		}
	}
	if secret {
		expression = "(() => { try { return (" + expression + "); } catch (_) { return { __proto__: null, hermes_vault_eval_failed: true }; } })()"
	}
	result, ok := p.request("evaluate", map[string]any{"target": p.target, "expression": expression})
	if !ok {
		return nil, vaultPageFailure("preview_unavailable", vaultPreviewFallback)
	}
	if secret {
		if err := vaultLeaseError(p.env); err != nil {
			return nil, err
		}
	}
	value := result["result"]
	if secret {
		if object, ok := value.(map[string]any); ok && object["hermes_vault_eval_failed"] == true {
			return nil, errors.New(vaultPreviewFallback)
		}
	}
	return parseVaultJSON(value), nil
}

func (p *vaultPreviewPage) insertText(string, int) error {
	return errors.New("trusted input is unavailable in the in-app browser")
}
func (p *vaultPreviewPage) close() {
	_, _ = p.request("close", map[string]any{"target": p.target})
}

func parseVaultJSON(value any) any {
	for i := 0; i < 2; i++ {
		text, ok := value.(string)
		if !ok {
			break
		}
		var parsed any
		if json.Unmarshal([]byte(text), &parsed) != nil {
			break
		}
		value = parsed
	}
	return value
}

func vaultNonce() string {
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(random[:])
}

// BrowserVault is the model-blind autofill tool. Secret values are resolved
// only after the current page's exact origin has been checked.
func BrowserVault(args map[string]any, env Env) string {
	action := strings.TrimSpace(argString(args, "action", ""))
	switch action {
	case "list":
		return browserVaultList(env)
	case "unlock":
		return browserVaultUnlock(strings.TrimSpace(argString(args, "backend", "")), env)
	case "fill", "save_login", "enter_code":
		return browserVaultPageAction(action, args, env)
	default:
		return officialJSON(map[string]any{"success": false, "error": fmt.Sprintf("Unknown action %q; use list, fill, save_login, enter_code or unlock.", action)})
	}
}

func browserVaultList(env Env) string {
	profile := browser.ProfileKey(env.HermesHome)
	locked := []any{}
	errors := []any{}
	items, err := localVaultBackend{profile: profile}.list()
	if err != nil {
		errors = append(errors, map[string]any{"backend": "local", "error": err.Error()})
	}
	rows := make([]any, 0, len(items))
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		row := map[string]any{"handle": item["id"], "backend": "local", "label": item["label"], "kind": item["kind"], "origin": item["origin"], "available": item["kind"] == "login" || item["origin"] != nil}
		for _, key := range []string{"identifier", "identifier_type", "has_otp"} {
			if value, ok := item[key]; ok {
				row[key] = value
			}
		}
		if item["has_otp"] == true {
			row["two_factor"] = "automatic"
		} else if item["backend"] == "onepassword" || item["backend"] == "bitwarden" {
			row["two_factor"] = "automatic if the manager stores a TOTP seed, else the user is asked"
		}
		if allowed, ok := item["allowed_origins"].([]string); ok && len(allowed) > 1 {
			row["allowed_origins"] = allowed
		}
		rows = append(rows, row)
	}
	out := map[string]any{"success": true, "items": rows}
	if len(rows) == 0 {
		out["hint"] = "No saved logins. On a login page, call browser_vault action=save_login to ask the user to save one. Never type a password yourself or ask for one in chat, even if it is shown on the page."
	}
	backends := vault.EnabledLoginBackends(profile)
	for _, backend := range backends {
		if !backend.IsUnlocked() {
			unlock := "browser_vault action=unlock"
			if env.VaultPrompt == nil {
				unlock = "unavailable_in_this_session"
			}
			locked = append(locked, map[string]any{"backend": backend.Name, "display_name": backend.DisplayName, "unlock": unlock})
			continue
		}
		metas, err := backend.ListItems()
		if err != nil {
			errors = append(errors, map[string]any{"backend": backend.Name, "error": err.Error()})
			continue
		}
		for _, item := range metas {
			row := map[string]any{"handle": item["id"], "backend": backend.Name, "label": item["label"], "kind": item["kind"], "origin": item["origin"], "available": item["kind"] == "login" || item["origin"] != nil}
			for _, key := range []string{"identifier", "identifier_type", "has_otp"} {
				if value, ok := item[key]; ok {
					row[key] = value
				}
			}
			row["two_factor"] = "automatic if the manager stores a TOTP seed, else the user is asked"
			if allowed, ok := item["allowed_origins"].([]string); ok && len(allowed) > 1 {
				row["allowed_origins"] = allowed
			}
			rows = append(rows, row)
		}
	}
	out["items"] = rows
	if len(locked) > 0 {
		out["locked"] = locked
	}
	if len(errors) > 0 {
		out["errors"] = errors
	}
	for _, source := range vault.SourcesFor(profile) {
		if !source.Enabled || !source.NeedsUnlock || source.Unlocked {
			continue
		}
		found := false
		for _, row := range locked {
			if strMapValue(row.(map[string]any)["backend"]) == source.Name {
				found = true
			}
		}
		if !found {
			unlock := "browser_vault action=unlock"
			if env.VaultPrompt == nil {
				unlock = "unavailable_in_this_session"
			}
			locked = append(locked, map[string]any{"backend": source.Name, "display_name": source.DisplayName, "unlock": unlock})
		}
	}
	if len(locked) > 0 {
		out["locked"] = locked
	}
	return officialJSON(out)
}

func browserVaultUnlock(backend string, env Env) string {
	manager := vault.NewLoginBackend(browser.ProfileKey(env.HermesHome), backend)
	if !vault.KnownExternal(backend) || !vault.IsProfileEnabled(browser.ProfileKey(env.HermesHome), backend) {
		return officialJSON(map[string]any{"success": false, "error": fmt.Sprintf("No unlockable vault backend named %q.", backend)})
	}
	if manager.IsUnlocked() {
		return officialJSON(map[string]any{"success": true, "backend": backend, "already_unlocked": true})
	}
	if env.VaultPrompt == nil {
		return officialJSON(map[string]any{"success": false, "error_type": "unlock_unavailable", "error": fmt.Sprintf("%s is locked and this session cannot prompt for the master password (headless/cron/API). Unlock it from an interactive Hermes session or the Desktop app first.", manager.DisplayName)})
	}
	answer, ok := vaultPrompt(env, "vault.unlock_prompt", map[string]any{"backend": backend, "display_name": manager.DisplayName})
	if !ok {
		return vaultPromptUnavailable("unlock", fmt.Sprintf("unlock %s from an interactive Hermes session or the Desktop app first", manager.DisplayName))
	}
	master := argString(answer, "password", "")
	clear(answer)
	defer clear([]byte(master))
	if master == "" {
		return officialJSON(map[string]any{"success": false, "error_type": "unlock_cancelled", "error": fmt.Sprintf("The user declined to unlock %s.", manager.DisplayName)})
	}
	owner := env.VaultUnlockOwner
	if owner == "" {
		owner = vaultTask(env)
	}
	if err := manager.UnlockSession(master, owner); err != nil {
		return officialJSON(map[string]any{"success": false, "error_type": "unlock_failed", "error": err.Error()})
	}
	return officialJSON(map[string]any{"success": true, "backend": backend})
}

func browserVaultPageAction(action string, args map[string]any, env Env) string {
	target := strings.TrimSpace(argString(args, "target", "browser"))
	if target == "" {
		target = "browser"
		if env.Desktop != nil && browser.DefaultManager.Raw(env.HermesHome) == "" && vaultPageBackend(env) == nil {
			target = "preview"
		}
	}
	if target != "browser" && target != "preview" {
		return officialJSON(map[string]any{"success": false, "error_type": "invalid_target", "error": "target must be 'browser' or 'preview'."})
	}
	if target == "preview" {
		env.VaultDisableDesktopFence = true
	}
	return vaultRunFenced(env, func() string {
		return browserVaultOpenPage(action, args, env, target)
	})
}

func browserVaultOpenPage(action string, args map[string]any, env Env, target string) string {
	var page vaultPage
	if target == "preview" {
		if env.Desktop == nil {
			return officialJSON(map[string]any{"success": false, "error_type": "preview_unavailable", "error": vaultPreviewFallback})
		}
		preview := &vaultPreviewPage{env: env}
		opened, ok := preview.request("open", map[string]any{})
		if !ok || argString(opened, "target", "") == "" {
			return officialJSON(map[string]any{"success": false, "error_type": "preview_unavailable", "error": vaultPreviewFallback})
		}
		preview.target = argString(opened, "target", "")
		page = preview
	} else {
		if plugin := vaultPageBackend(env); plugin != nil {
			env.VaultDisableDesktopFence = true
			page = &vaultPluginPage{env: env, backend: plugin}
		} else {
			supervisor := browser.DefaultManager.Supervisor(env.HermesHome, vaultTask(env))
			if supervisor == nil {
				endpoint := browser.DefaultManager.Raw(env.HermesHome)
				if endpoint == "" {
					return officialJSON(map[string]any{"success": false, "error_type": "supervisor_required", "error": "Vault fill requires the supervised browser session (direct CDP WebSocket), and this task has none. Open the page with browser_exec and retry."})
				}
				resolved, err := browser.Resolve(context.Background(), endpoint)
				if err != nil {
					return officialJSON(map[string]any{"success": false, "error_type": "supervisor_required", "error": "Vault fill requires the supervised browser session (direct CDP WebSocket), and this task has none. Open the page with browser_exec and retry."})
				}
				supervisor, err = browser.DefaultManager.EnsureSupervisor(context.Background(), env.HermesHome, vaultTask(env), resolved)
				if err != nil {
					return officialJSON(map[string]any{"success": false, "error_type": "supervisor_required", "error": "Vault fill requires the supervised browser session (direct CDP WebSocket), and this task has none. Open the page with browser_exec and retry."})
				}
			}
			if supervisor.CurrentPageSession() == "" {
				return officialJSON(map[string]any{"success": false, "error_type": "supervisor_required", "error": "Vault fill requires the supervised browser session (direct CDP WebSocket), and this task has none. Open the page with browser_exec and retry."})
			}
			page = &vaultCDPPage{env: env, super: supervisor, session: supervisor.CurrentPageSession(), document: supervisor.Document(supervisor.CurrentPageSession())}
			page.(*vaultCDPPage).pageBackend = plugin
		}
	}
	defer page.close()
	return browserVaultOnPage(action, args, page, env)
}

func browserVaultOnPage(action string, args map[string]any, page vaultPage, env Env) string {
	switch action {
	case "fill":
		return browserVaultFill(strings.TrimSpace(argString(args, "handle", "")), page, env)
	case "save_login":
		return browserVaultSaveLogin(strings.TrimSpace(argString(args, "label", "")), page, env)
	case "enter_code":
		return browserVaultEnterCode(strings.TrimSpace(argString(args, "handle", "")), page, env)
	}
	return officialJSON(map[string]any{"success": false, "error": "unknown vault action"})
}

// VaultPreviewFill executes the user-triggered Browser bar fill on the exact
// tab target minted by the renderer. It never opens or closes another tab.
func VaultPreviewFill(handle, target string, env Env) map[string]any {
	env.VaultDisableDesktopFence = true
	page := &vaultPreviewPage{env: env, target: target}
	raw := browserVaultOnPage("fill", map[string]any{"handle": handle}, page, env)
	value := parseVaultJSON(raw)
	object, ok := value.(map[string]any)
	if !ok {
		return map[string]any{"success": false, "error_type": "preview_unavailable", "error": vaultPreviewFallback}
	}
	out := map[string]any{}
	for _, key := range []string{"success", "filled_fields", "origin", "error", "error_type"} {
		if value, ok := object[key]; ok {
			out[key] = value
		}
	}
	return out
}

func vaultTask(env Env) string {
	if strings.TrimSpace(env.TaskID) == "" {
		return "default"
	}
	return env.TaskID
}

// SetVaultUnlockOwner binds manager tokens to a session other than the task.
func SetVaultUnlockOwner(env *Env, owner string) {
	if env != nil && strings.TrimSpace(owner) != "" {
		env.VaultUnlockOwner = strings.TrimSpace(owner)
	}
}

func vaultFailure(message string) string {
	return officialJSON(map[string]any{"success": false, "error": redact.Force(message)})
}

func vaultTypedFailure(errorType, message string) string {
	return officialJSON(map[string]any{"success": false, "error_type": errorType, "error": redact.Force(message)})
}

func vaultPrompt(env Env, method string, params map[string]any) (map[string]any, bool) {
	if env.VaultPrompt == nil {
		return nil, false
	}
	return env.VaultPrompt(method, params)
}

func vaultPromptUnavailable(kind, fallback string) string {
	return vaultTypedFailure("prompt_unavailable", fmt.Sprintf("No client answered the %s prompt (none is attached, it cannot show the card, or nobody responded in time). Tell the user to %s.", kind, fallback))
}

func vaultCurrentOrigin(page vaultPage) (string, error) {
	value, err := page.evaluate("window.location.href", false)
	if err != nil {
		return "", err
	}
	href := strings.Trim(strings.TrimSpace(fmt.Sprint(value)), `"'`)
	if href == "" || href == "about:blank" || href == "<nil>" {
		return "", errors.New("no page origin")
	}
	return vault.NormalizeOrigin(href)
}

func vaultFocusPage(page vaultPage, origins []string, kind string) {
	cdp, ok := page.(*vaultCDPPage)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	focused, err := cdp.super.FocusPage(ctx, origins, vaultTabProbe(kind), 8*time.Second)
	if err != nil {
		return
	}
	if session := strMapValue(focused["session_id"]); session != "" {
		cdp.session = session
		cdp.document = cdp.super.Document(session)
	}
}

func vaultBoundPage(page vaultPage, handle string, env Env, kind string) (string, map[string]any, string) {
	backend := vaultBackendFor(env, handle)
	return vaultBoundPageWithBackend(page, handle, backend, kind)
}

func vaultBoundPageWithBackend(page vaultPage, handle string, backend vaultBackend, kind string) (string, map[string]any, string) {
	if backend == nil {
		return "", nil, officialJSON(map[string]any{"success": false, "error": fmt.Sprintf("No vault item with handle %q. Use browser_vault action=list. To save a credential: run `hermes vault add` in a terminal, or in the desktop app open Settings → Credential Vault.", handle)})
	}
	meta, err := backend.GetMeta(handle)
	if err != nil || meta == nil {
		if errors.Is(err, vault.ErrUnlockRequired) {
			return "", nil, vaultTypedFailure("unlock_required", fmt.Sprintf("%s is locked. Call browser_vault action=unlock, then retry.", backend.Name()))
		}
		return "", nil, officialJSON(map[string]any{"success": false, "error": fmt.Sprintf("No vault item with handle %q. Use browser_vault action=list. To save a credential: run `hermes vault add` in a terminal, or in the desktop app open Settings → Credential Vault.", handle)})
	}
	allowed := vaultSavedOrigins(meta)
	if len(allowed) == 0 {
		return "", nil, vaultTypedFailure("no_origin", fmt.Sprintf("Vault item %q has no bound origin; %s items are filled only on the site they were saved for.", handle, meta["kind"]))
	}
	if supervisorPage, ok := page.(*vaultCDPPage); ok {
		probeKind := kind
		if probeKind == "" {
			probeKind = strMapValue(meta["kind"])
		}
		vaultFocusPage(supervisorPage, allowed, probeKind)
	}
	origin, err := vaultCurrentOrigin(page)
	if err != nil {
		return "", nil, vaultFailure("Could not determine the current page origin. Navigate to the login page first.")
	}
	if !vaultOriginAllowed(origin, allowed) {
		return "", nil, vaultTypedFailure("origin_mismatch", fmt.Sprintf("Refused: current page origin (%s) does not match the vault item's bound origin(s) (%s). Vault fills only run on the exact origin(s) the credential was saved for.", origin, strings.Join(allowed, ", ")))
	}
	meta["backend_name"] = backend.Name()
	return origin, meta, ""
}

func vaultSavedOrigins(meta map[string]any) []string {
	out := []string{}
	add := func(raw string) {
		origin, err := vault.NormalizeOrigin(raw)
		if err != nil {
			return
		}
		if !vaultOriginAllowed(origin, out) {
			out = append(out, origin)
		}
	}
	switch origins := meta["allowed_origins"].(type) {
	case []string:
		for _, origin := range origins {
			add(origin)
		}
	case []any:
		for _, value := range origins {
			add(strMapValue(value))
		}
	}
	if len(out) == 0 {
		add(strMapValue(meta["origin"]))
	}
	return out
}

func vaultOriginAllowed(origin string, allowed []string) bool {
	for _, value := range allowed {
		if value == origin {
			return true
		}
	}
	return false
}

func vaultTabProbe(kind string) string {
	selector := "input[type=password]"
	switch kind {
	case "payment":
		selector = "input[autocomplete^=cc-], [name*=card i], [placeholder*=card i], [name*=cvc i], [name*=cvv i]"
	case "address":
		selector = "input[autocomplete^=address-], [autocomplete=postal-code], [name*=address i], [name*=zip i], [name*=postal i]"
	case "otp":
		selector = "input[autocomplete=one-time-code], input[name*=otp i], input[name*=code i], input[id*=otp i], input[id*=code i], input[name*=totp i], input[aria-label*=code i]"
	}
	quoted, _ := json.Marshal(selector)
	shown := `(e) => { const st = getComputedStyle(e); return st.display !== 'none' && st.visibility !== 'hidden' && e.getClientRects().length !== 0; }`
	return `((s, shown) => { const w = (r) => Array.from(r.querySelectorAll(s)).some(shown) || Array.from(r.querySelectorAll('*')).some((e) => e.shadowRoot && w(e.shadowRoot)); return w(document); })(` + string(quoted) + `, ` + shown + `)`
}

func browserVaultFill(handle string, page vaultPage, env Env) string {
	backend := vaultBackendFor(env, handle)
	if backend == nil {
		return officialJSON(map[string]any{"success": false, "error": fmt.Sprintf("No vault item with handle %q. Use browser_vault action=list. To save a credential: run `hermes vault add` in a terminal, or in the desktop app open Settings → Credential Vault.", handle)})
	}
	if external, ok := backend.(managerVaultBackend); ok && !external.manager.IsUnlocked() {
		unlocked := parseVaultJSON(browserVaultUnlock(external.Name(), env))
		if object, _ := unlocked.(map[string]any); object["success"] != true {
			return officialJSON(unlocked)
		}
	}
	snapshotBackend, err := vaultSnapshotForFill(backend, handle)
	if err != nil {
		if errors.Is(err, vault.ErrUnlockRequired) {
			return vaultTypedFailure("unlock_required", fmt.Sprintf("%s is locked. Call browser_vault action=unlock, then retry.", backend.Name()))
		}
		return officialJSON(map[string]any{"success": false, "error": fmt.Sprintf("No vault item with handle %q. Use browser_vault action=list. To save a credential: run `hermes vault add` in a terminal, or in the desktop app open Settings → Credential Vault.", handle)})
	}
	origin, meta, refusal := vaultBoundPageWithBackend(page, handle, snapshotBackend, "")
	if refusal != "" {
		return refusal
	}
	kind := strMapValue(meta["kind"])
	if kind == "payment" {
		if env.VaultApproval == nil {
			return vaultPromptUnavailable("payment confirmation", "confirm the card fill from an interactive Hermes session")
		}
		answered, accept := env.VaultApproval(fmt.Sprintf("Fill payment card '%s' on %s", meta["label"], origin), "The agent wants to enter your saved card details into this checkout page. The card number and CVC never enter the conversation. Approve only if you intend to pay here.")
		if !answered {
			return vaultPromptUnavailable("payment confirmation", "confirm the card fill from an interactive Hermes session")
		}
		if !accept {
			return vaultTypedFailure("payment_declined", "The user did not confirm filling this payment card. Do not retry; ask them instead.")
		}
	}
	return vaultFillResolved(page, env, handle, origin, meta, snapshotBackend, true)
}

func vaultSnapshotForFill(backend vaultBackend, handle string) (vaultBackend, error) {
	if snapshotter, ok := backend.(vaultBackendSnapshotter); ok {
		return snapshotter.SnapshotForFill(handle)
	}
	if external, ok := backend.(managerVaultBackend); ok {
		snapshot, err := external.manager.Snapshot(handle)
		if err != nil {
			return nil, err
		}
		return vaultSnapshotBackend{vaultBackend: external, snapshot: snapshot}, nil
	}
	return backend, nil
}

func vaultInspect(page vaultPage, nonce string) ([]map[string]any, string) {
	value, err := page.evaluate(vault.BuildInspectionJS(nonce), false)
	if err != nil {
		return nil, vaultFailure("Could not inspect page inputs: " + err.Error())
	}
	value = parseVaultJSON(value)
	rows, ok := value.([]any)
	if !ok {
		return nil, vaultFailure("Page input inspection returned no usable controls.")
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if object, ok := row.(map[string]any); ok {
			out = append(out, object)
		}
	}
	return out, ""
}

func vaultClassify(raw []map[string]any, kind string) ([]vault.LoginControl, []vault.ClassifiedLoginControl) {
	controls := make([]vault.LoginControl, 0, len(raw))
	classified := []vault.ClassifiedLoginControl{}
	for _, row := range raw {
		control, ok := vault.LoginControlFromMap(row)
		if !ok {
			continue
		}
		controls = append(controls, control)
		var item *vault.ClassifiedLoginControl
		if kind == "login" {
			item = vault.ClassifyLoginControl(control)
		} else {
			item = vault.ClassifyCheckoutControl(control)
		}
		if item != nil {
			classified = append(classified, *item)
		}
	}
	return controls, classified
}

func vaultFillResolved(page vaultPage, env Env, handle, origin string, meta map[string]any, backend vaultBackend, withIdentifier bool) string {
	kind := strMapValue(meta["kind"])
	nonce := vaultNonce()
	defer page.evaluate(vault.BuildUnstampJS(nonce), false)
	raw, failure := vaultInspect(page, nonce)
	if failure != "" {
		return failure
	}
	controls, classified := vaultClassify(raw, kind)
	if len(classified) == 0 {
		return vaultFailure(fmt.Sprintf("No %s form fields were found on the current page.", kind))
	}
	secret, err := backend.ResolveSecret(handle)
	if err != nil {
		return vaultFailure(err.Error())
	}
	defer clear(secret)
	var fills []vault.VaultFill
	var identifierFill *vault.VaultFill
	if kind == "login" {
		password := secret["password"]
		fills = vault.SelectPasswordFill(classified, password)
		if withIdentifier {
			identifier := strMapValue(meta["identifier"])
			if selected := vaultSelectIdentifier(classified, controls, fills, identifier, strMapValue(meta["identifier_type"])); len(selected) > 0 {
				identifierFill = &selected[0]
				fills = append(fills, selected...)
			}
		}
	} else {
		fills = vault.SelectCheckoutFills(classified, secret, vault.CheckoutFieldTokens(kind))
	}
	if len(fills) == 0 {
		return vaultFailure(fmt.Sprintf("No fillable %s field matched the saved item on this page.", kind))
	}
	profile := browser.ProfileKey(env.HermesHome)
	for _, value := range secret {
		redact.RegisterProfileVaultValue(profile, value)
	}
	if kind == "login" {
		redact.RegisterProfileVaultValue(profile, secret["password"])
	}
	jsFills := fills
	if identifierFill != nil {
		if cdp, ok := page.(*vaultCDPPage); ok {
			value, err := cdp.evaluate(vault.BuildFrameProbeJS(), false)
			if err != nil {
				if result := vaultErrorResult(err); result != "" {
					return result
				}
				return vaultFailure("The browser could not inspect the page before typing the identifier.")
			}
			hasFrame, _ := value.(bool)
			if !hasFrame {
				trusted, refusal := vaultTrustedIdentifier(cdp, env, *identifierFill, origin, nonce)
				if refusal != "" {
					return refusal
				}
				if trusted {
					jsFills = fills[:len(fills)-1]
				}
			}
		}
	}
	if len(jsFills) > 0 {
		if refusal := vaultWrite(page, jsFills, origin, nonce); refusal != "" {
			return refusal
		}
	}
	if refusal := vaultReadBack(page, fills, origin, nonce, profile); refusal != "" {
		return refusal
	}
	out := map[string]any{"success": true, "filled_fields": len(fills), "backend": backend.Name(), "kind": kind, "origin": origin}
	if kind == "login" {
		out["identifier_filled"] = identifierFill != nil
		next := "Submit."
		if strMapValue(meta["identifier"]) != "" && identifierFill == nil {
			next = "Type the identifier into the username field if the form has one, then submit."
		}
		next += " If the site then asks for a verification code, call browser_vault action=enter_code with this handle"
		if meta["has_otp"] == true {
			next += " (a code will be generated automatically)."
		} else {
			next += "."
		}
		out["next"] = next
	} else {
		fields := make([]string, 0, len(fills))
		for _, fill := range fills {
			fields = append(fields, fill.Token)
		}
		sort.Strings(fields)
		out["fields"] = fields
	}
	return officialJSON(out)
}

func vaultSelectIdentifier(classified []vault.ClassifiedLoginControl, controls []vault.LoginControl, password []vault.VaultFill, identifier, identifierType string) []vault.VaultFill {
	if identifier == "" {
		return nil
	}
	anchor := -1
	form := (*int)(nil)
	if len(password) > 0 {
		anchor = password[0].Index
		for _, item := range classified {
			if item.Control.Index == anchor {
				form = item.Control.FormIndex
				break
			}
		}
	}
	best := -1
	for i, item := range classified {
		if item.Token != "username" && item.Token != "email" && item.Token != "tel" {
			continue
		}
		if anchor >= 0 && !sameOptionalForm(item.Control.FormIndex, form) {
			continue
		}
		if item.Score != 100 && len(vault.ClassifyOTPControls([]vault.LoginControl{item.Control})) > 0 {
			continue
		}
		if best < 0 || item.Score > classified[best].Score || item.Score == classified[best].Score && item.Control.Index < classified[best].Control.Index {
			best = i
		}
	}
	if best >= 0 {
		token := classified[best].Token
		if identifierType == "phone" {
			token = "tel"
		}
		return []vault.VaultFill{{Index: classified[best].Control.Index, Token: token, Value: identifier}}
	}
	if anchor < 0 {
		return nil
	}
	candidates := []vault.LoginControl{}
	for _, control := range controls {
		if control.Index == anchor || !oneOf(control.Type, []string{"text", "tel", "email"}) || !sameOptionalForm(control.FormIndex, form) || vault.IsExcludedLoginControl(control) || len(vault.ClassifyOTPControls([]vault.LoginControl{control})) > 0 {
			continue
		}
		candidates = append(candidates, control)
	}
	if len(candidates) != 1 {
		return nil
	}
	token := "username"
	if identifierType == "phone" {
		token = "tel"
	}
	return []vault.VaultFill{{Index: candidates[0].Index, Token: token, Value: identifier}}
}

func sameOptionalForm(a, b *int) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func vaultTrustedIdentifier(page *vaultCDPPage, env Env, fill vault.VaultFill, origin, nonce string) (bool, string) {
	value, err := page.evaluate(vault.BuildOriginCheckJS(origin), true)
	if err != nil || !vaultVerdictOK(value) {
		if kind := vaultErrorType(err); kind != "" {
			return false, vaultTypedFailure(kind, err.Error())
		}
		return false, vaultOriginChanged(origin, value)
	}
	focus, err := page.evaluate(vault.BuildFocusJS([]vault.VaultFill{fill}, origin, nonce, true), true)
	if err != nil {
		if result := vaultErrorResult(err); result != "" {
			return false, result
		}
		return false, vaultFailure("The browser could not verify the identifier field. Nothing was filled.")
	}
	object, _ := focus.(map[string]any)
	if strMapValue(object["refused"]) == "frame_on_page" {
		return false, vaultTypedFailure("frame_on_page", "Refused: a frame appeared on the page before the value could be typed; a frame can take the focus. Nothing further was typed.")
	}
	if strMapValue(object["refused"]) == "origin_changed" {
		return false, vaultOriginChanged(origin, focus)
	}
	if vaultIntValue(object["focused"]) != fill.Index {
		return false, vaultTypedFailure("focus_lost", "Refused: focus moved off the target field before the value could be typed. Nothing further was typed.")
	}
	if err := page.insertText(fill.Value, page.document); err != nil {
		if refusal := vaultLeaseRefusal(env); refusal != "" {
			return false, refusal
		}
		if errors.Is(err, browser.ErrSessionChanged) {
			return false, vaultTypedFailure("supervisor_required", vaultMovedError)
		}
		if errors.Is(err, browser.ErrDocumentChanged) {
			return false, vaultTypedFailure("page_navigated", "The page navigated after the focus check, before the value could be typed. Nothing further was typed; retry once the page settles.")
		}
		return false, vaultFailure("The browser refused the trusted input for one field. Nothing further was typed.")
	}
	verified, err := page.evaluate(vault.BuildFillVerifyJS([]vault.VaultFill{fill}, origin, nonce, false), true)
	if err != nil || !vaultReadbackLanded(verified, 1) {
		_, _ = page.evaluate(vault.BuildClearJS([]vault.VaultFill{fill}, origin, nonce), true)
		for _, char := range []rune(fill.Value) {
			focus, err = page.evaluate(vault.BuildFocusJS([]vault.VaultFill{fill}, origin, nonce, true), true)
			if err != nil {
				if result := vaultErrorResult(err); result != "" {
					return false, result
				}
				return false, vaultFailure("The browser could not verify the identifier field. Nothing further was typed.")
			}
			object, _ = focus.(map[string]any)
			if strMapValue(object["refused"]) == "frame_on_page" {
				return false, vaultTypedFailure("frame_on_page", "Refused: a frame appeared on the page before the value could be typed; a frame can take the focus. Nothing further was typed.")
			}
			if strMapValue(object["refused"]) == "origin_changed" {
				return false, vaultOriginChanged(origin, focus)
			}
			if vaultIntValue(object["focused"]) != fill.Index {
				return false, vaultTypedFailure("focus_lost", "Refused: focus moved off the target field before the value could be typed. Nothing further was typed.")
			}
			if err := page.insertText(string(char), page.document); err != nil {
				if refusal := vaultLeaseRefusal(env); refusal != "" {
					return false, refusal
				}
				return false, vaultFailure("The browser refused the trusted input for one field. Nothing further was typed.")
			}
			time.Sleep(60 * time.Millisecond)
		}
		verified, err = page.evaluate(vault.BuildFillVerifyJS([]vault.VaultFill{fill}, origin, nonce, false), true)
		if err != nil || !vaultReadbackLanded(verified, 1) {
			return false, vaultTypedFailure("fill_reverted", "The page rejected the value: the field did not hold it after it was typed key by key. Nothing is filled.")
		}
	}
	return true, ""
}

func vaultVerdictOK(value any) bool {
	object, _ := value.(map[string]any)
	return object["ok"] == true
}

func vaultOriginChanged(origin string, value any) string {
	found := "unknown"
	if object, ok := value.(map[string]any); ok && strMapValue(object["found"]) != "" {
		found = strMapValue(object["found"])
	}
	return vaultTypedFailure("origin_changed", fmt.Sprintf("Refused: the page navigated away from the bound origin (%s) before the fill could run (now on %s). Nothing was written.", origin, found))
}

func vaultWrite(page vaultPage, fills []vault.VaultFill, origin, nonce string) string {
	value, err := page.evaluate(vault.BuildFillJS(fills, origin, nonce), true)
	if err != nil {
		if result := vaultErrorResult(err); result != "" {
			return result
		}
		return vaultFailure("The browser could not run the vault script.")
	}
	object, _ := value.(map[string]any)
	if strMapValue(object["refused"]) == "origin_changed" {
		return vaultOriginChanged(origin, value)
	}
	if vaultIntValue(object["filled"]) == 0 {
		return vaultTypedFailure("fill_not_written", "No field accepted the write: nothing was filled on this page.")
	}
	return ""
}

func vaultReadbackLanded(value any, expected int) bool {
	object, _ := value.(map[string]any)
	return vaultIntValue(object["landed"]) == expected && vaultIntValue(object["reverted"]) == 0
}

func vaultReadBack(page vaultPage, fills []vault.VaultFill, origin, nonce, profile string) string {
	started := time.Now()
	var heldSince time.Time
	for {
		time.Sleep(10 * time.Millisecond)
		value, err := page.evaluate(vault.BuildFillVerifyJS(fills, origin, nonce, false), true)
		if err != nil {
			if result := vaultErrorResult(err); result != "" {
				return result
			}
			return vaultTypedFailure("fill_unverified", "The page could not be read back; treating the fill as failed rather than claiming it landed.")
		}
		object, _ := value.(map[string]any)
		if strMapValue(object["refused"]) == "origin_changed" {
			return vaultTypedFailure("origin_changed", fmt.Sprintf("The page left the bound origin (%s) before the fill could be read back (now on %s); treating it as failed.", origin, strMapValue(object["found"])))
		}
		landed, reverted := vaultIntValue(object["landed"]), vaultIntValue(object["reverted"])
		now := time.Now()
		if landed != len(fills) {
			heldSince = time.Time{}
			if now.Sub(started) >= 500*time.Millisecond {
				return vaultTypedFailure("fill_reverted", fmt.Sprintf("The page did not keep the value: %d of %d field(s) reverted or were re-rendered. Nothing is filled.", reverted, len(fills)))
			}
			continue
		}
		if heldSince.IsZero() {
			heldSince = now
		}
		if now.Sub(heldSince) >= 200*time.Millisecond {
			_, _ = page.evaluate(vault.BuildUnstampJS(nonce), false)
			return ""
		}
	}
}

func vaultIntValue(value any) int {
	switch v := value.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	case string:
		var n int
		_, _ = fmt.Sscan(strings.TrimSpace(v), &n)
		return n
	}
	return 0
}

func browserVaultSaveLogin(label string, page vaultPage, env Env) string {
	vaultFocusPage(page, nil, "login")
	origin, err := vaultCurrentOrigin(page)
	if err != nil {
		return vaultFailure("Open the site's login page first; the login is saved for that page's origin.")
	}
	host := strings.TrimPrefix(origin, "http://")
	host = strings.TrimPrefix(host, "https://")
	if label == "" {
		label = host
	}
	answer, ok := vaultPrompt(env, "vault.save_login", map[string]any{"origin": origin, "site": host})
	if !ok {
		return vaultPromptUnavailable("save-login", fmt.Sprintf("run `hermes vault add` or use Desktop → Settings → Passwords & Logins for %s", origin))
	}
	identifier := strings.TrimSpace(argString(answer, "identifier", ""))
	password := argString(answer, "password", "")
	if identifier == "" || password == "" {
		return vaultTypedFailure("save_declined", "The user chose not to save a login for this site. Do not ask again this turn.")
	}
	identifierType := "username"
	if strings.Contains(identifier, "@") {
		identifierType = "email"
	} else if looksLikePhone(identifier) {
		identifierType = "phone"
	}
	meta, err := vault.StoreFor(browser.ProfileKey(env.HermesHome)).AddItem("login", label, origin, map[string]any{"identifier": identifier, "identifier_type": identifierType, "password": password})
	clear(answer)
	if err != nil {
		return vaultTypedFailure("save_failed", err.Error())
	}
	handle := strMapValue(meta["id"])
	fill := browserVaultFill(handle, page, env)
	return officialJSON(map[string]any{"success": true, "handle": handle, "origin": origin, "identifier": identifier, "identifier_type": identifierType, "fill": parseVaultJSON(fill), "next": "The login is saved. Submit the form when it is filled."})
}

func looksLikePhone(identifier string) bool {
	digits := 0
	for _, r := range identifier {
		if r >= '0' && r <= '9' {
			digits++
		} else if !strings.ContainsRune("+()-. \t", r) {
			return false
		}
	}
	return digits >= 7
}

func browserVaultEnterCode(handle string, page vaultPage, env Env) string {
	return browserVaultEnterCodeWithBackend(handle, vaultBackendFor(env, handle), page, env)
}

func browserVaultEnterCodeWithBackend(handle string, backend vaultBackend, page vaultPage, env Env) string {
	origin := ""
	meta := map[string]any(nil)
	var snapshotBackend vaultBackend
	if handle != "" && backend != nil {
		var err error
		snapshotBackend, err = vaultSnapshotForFill(backend, handle)
		if err == nil {
			meta, err = snapshotBackend.GetMeta(handle)
			if err != nil {
				meta = nil
			}
		}
	}
	if meta != nil {
		var refusal string
		origin, meta, refusal = vaultBoundPageWithBackend(page, handle, snapshotBackend, "otp")
		if refusal != "" {
			if result, ok := parseVaultJSON(refusal).(map[string]any); ok && result["error_type"] == "origin_mismatch" {
				result["next"] = "If this page asks for the code of a different account, call enter_code without a handle so the user is asked."
				return officialJSON(result)
			}
			return refusal
		}
	} else {
		vaultFocusPage(page, nil, "otp")
		var err error
		origin, err = vaultCurrentOrigin(page)
		if err != nil {
			return vaultFailure("No page with a code field is open.")
		}
	}
	nonce := vaultNonce()
	defer page.evaluate(vault.BuildUnstampJS(nonce), false)
	raw, failure := vaultInspect(page, nonce)
	if failure != "" {
		return failure
	}
	controls, _ := vaultClassify(raw, "otp")
	otp := vault.ClassifyOTPControls(controls)
	if len(otp) == 0 {
		return vaultTypedFailure("no_code_field", "No one-time-code field on the current page. If the site wants a passkey, hardware key or an approval tap in an app, tell the user to complete it on their device and wait for the page to move on.")
	}
	code := ""
	source := "user"
	if meta != nil {
		if backend != nil {
			if strMapValue(meta["backend_name"]) == "local" {
				secret, err := backend.ResolveSecret(handle)
				if err == nil && secret["otp_secret"] != "" {
					code, err = vault.TOTPNow(secret["otp_secret"], time.Now())
					clear(secret)
				}
				if err == nil && code != "" {
					source = "local"
				}
			} else if otp, err := backend.ResolveOTP(handle); err == nil && otp != "" {
				code, source = otp, backend.Name()
			}
		}
	}
	if code == "" {
		site := strings.TrimPrefix(origin, "http://")
		site = strings.TrimPrefix(site, "https://")
		answer, ok := vaultPrompt(env, "vault.code", map[string]any{"site": site, "hint": ""})
		if !ok {
			return vaultTypedFailure("prompt_unavailable", fmt.Sprintf("%s asks for a one-time code and this session cannot ask the user (headless/cron/API). Save an authenticator key for this login so codes can be generated automatically.", site))
		}
		code = strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(argString(answer, "code", "")))
		clear(answer)
		if code == "" {
			return vaultTypedFailure("code_declined", "The user did not enter a code. Do not ask again this turn.")
		}
	}
	redact.RegisterProfileVaultValue(browser.ProfileKey(env.HermesHome), code)
	fills := vault.BuildOTPFills(otp, code)
	if refusal := vaultWrite(page, fills, origin, nonce); refusal != "" {
		return refusal
	}
	return officialJSON(map[string]any{"success": true, "filled_fields": len(fills), "origin": origin, "source": source, "next": "Submit the form (many sites auto-submit when the last digit lands)."})
}
