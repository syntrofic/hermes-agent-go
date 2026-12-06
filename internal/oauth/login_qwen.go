package oauth

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// LoginQwenOpts configures the Qwen OAuth "login" path (official _qwen_oauth_login).
// Interactive device login was discontinued; this marks existing CLI credentials active
// or returns the discontinued AuthError.
type LoginQwenOpts struct {
	Store *Store
	// Home overrides the process home for ~/.qwen/oauth_creds.json (tests).
	Home string
	Out  io.Writer
}

// LoginQwen activates qwen-oauth from ~/.qwen/oauth_creds.json when present.
// Never dials live Qwen endpoints. Does not invent credentials when the CLI file is missing.
func LoginQwen(opt LoginQwenOpts) (LoginResult, error) {
	var zero LoginResult
	store := opt.Store
	if store == nil {
		store = DefaultStore()
	}
	home := strings.TrimSpace(opt.Home)
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return zero, NewAuthError(QwenOAuthDiscontinued, "qwen-oauth", "qwen_auth_missing", true)
		}
	}
	path := filepath.Join(home, ".qwen", "oauth_creds.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return zero, NewAuthError("Qwen CLI credentials not found. "+QwenOAuthDiscontinued, "qwen-oauth", "qwen_auth_missing", true)
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil || data == nil {
		return zero, NewAuthError("Invalid Qwen CLI credentials in "+path+".", "qwen-oauth", "qwen_auth_invalid", true)
	}
	at := strOf(data["access_token"])
	rt := strOf(data["refresh_token"])
	if at == "" && rt == "" {
		return zero, NewAuthError("Qwen CLI credentials missing tokens. "+QwenOAuthDiscontinued, "qwen-oauth", "qwen_auth_invalid", true)
	}
	resource := firstNonEmpty(strOf(data["resource_url"]), "portal.qwen.ai")
	base := DefaultQwenBaseURL
	if !strings.HasPrefix(resource, "http") {
		base = "https://" + strings.TrimRight(resource, "/") + "/v1"
	} else {
		base = strings.TrimRight(resource, "/")
	}
	state := pyval.NewMap()
	state.Set("access_token", at)
	state.Set("refresh_token", rt)
	state.Set("resource_url", base)
	if exp, ok := asInt(data["expiry_date"]); ok {
		state.Set("expires_at_ms", int64(exp))
	}
	state.Set("source", "qwen_cli")
	if err := store.SaveActiveProviderState("qwen-oauth", state); err != nil {
		return zero, err
	}
	if opt.Out != nil {
		_, _ = io.WriteString(opt.Out, "✓ Qwen OAuth credentials activated from Qwen CLI file.\n")
	}
	return LoginResult{Provider: "qwen-oauth", Source: "qwen_cli", BaseURL: base}, nil
}
