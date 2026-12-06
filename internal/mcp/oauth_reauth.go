package mcp

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// ReauthPrinter is the typography surface for login/reauth (official _info/_success/_warning/_error).
type ReauthPrinter struct {
	Out    io.Writer
	ErrOut io.Writer // device-code banner (official uses stderr)
}

func (p ReauthPrinter) Info(text string)    { fmt.Fprintf(p.Out, "  %s\n", text) }
func (p ReauthPrinter) Success(text string) { fmt.Fprintf(p.Out, "  ✓ %s\n", text) }
func (p ReauthPrinter) Warning(text string) { fmt.Fprintf(p.Out, "  ⚠ %s\n", text) }
func (p ReauthPrinter) Error(text string)   { fmt.Fprintf(p.Out, "  ✗ %s\n", text) }

func entryStr(entry *pyval.Map, key string) string {
	if entry == nil {
		return ""
	}
	v, ok := entry.Get(key)
	if !ok || v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func entryHas(entry *pyval.Map, key string) bool {
	if entry == nil {
		return false
	}
	v, ok := entry.Get(key)
	return ok && v != nil
}

// OAuthTokensPresent is official _oauth_tokens_present.
func OAuthTokensPresent(name string) bool {
	return NewTokenStorage(name).HasCachedTokens()
}

// ReauthOAuthServer is official _reauth_oauth_server. Returns true on success.
// flow overrides oauth.flow when non-empty ("browser" | "device").
func ReauthOAuthServer(name string, entry *pyval.Map, flow string, p ReauthPrinter) bool {
	url := entryStr(entry, "url")
	if url == "" {
		p.Error(fmt.Sprintf("Server '%s' has no URL — not an OAuth-capable server", name))
		return false
	}
	adoptOAuth := false
	auth := entryStr(entry, "auth")
	if auth != "oauth" {
		if entryHas(entry, "headers") || entryHas(entry, "auth") {
			p.Error(fmt.Sprintf("Server '%s' is not configured for OAuth (auth=%v)", name, entryGetRaw(entry, "auth")))
			p.Info("Use `hermes mcp remove` + `hermes mcp add` to reconfigure auth.")
			return false
		}
		// Anonymous HTTP: adopt OAuth (plugin server_json liveness not wired → skip that refuse).
		adoptOAuth = true
		entry = cloneEntry(entry)
		entry.Set("auth", "oauth")
		p.Info(fmt.Sprintf("Server '%s' has no auth configured — setting up OAuth for it.", name))
	}

	oauthCfg := OAuthCFG(entry)
	selected := flow
	if selected == "" {
		selected = strCfg(oauthCfg, "flow")
	}
	if selected == "" {
		selected = "browser"
	}
	if selected != "browser" && selected != "device" {
		p.Error("oauth.flow must be browser or device")
		return false
	}

	if selected == "browser" {
		NewTokenStorage(name).Remove(true)
	}

	fmt.Fprintln(p.Out)
	p.Info(fmt.Sprintf("Starting OAuth flow for '%s'...", name))

	ctx, cancel := context.WithTimeout(context.Background(), loginConnectTimeout(oauthCfg))
	defer cancel()

	var tools []Tool
	var probeErr error

	if selected == "device" {
		errOut := p.ErrOut
		if errOut == nil {
			errOut = io.Discard
		}
		if err := LoginDevice(ctx, name, url, oauthCfg, errOut); err != nil {
			p.Error(fmt.Sprintf("Authentication failed: %s", SanitizeError(err.Error())))
			return false
		}
	}

	tools, probeErr = probeHTTPWithToken(ctx, name, url, entry)
	if selected == "browser" && probeErr != nil {
		// Browser path: probe is the OAuth trigger in official; without an MCP OAuth SDK we
		// surface the connection failure the same way (no tokens written).
		p.Error(fmt.Sprintf("Authentication failed: %s", SanitizeError(probeErr.Error())))
		return false
	}
	if selected == "device" && probeErr != nil {
		// Device already wrote tokens; a probe failure still fails auth verification below
		// only when tokens are missing. If tokens exist, warn path is unused — treat as fail.
		p.Error(fmt.Sprintf("Authentication failed: %s", SanitizeError(probeErr.Error())))
		return false
	}

	if !OAuthTokensPresent(name) {
		p.Warning("Server responded, but no OAuth token was obtained — authentication did not complete.")
		fmt.Fprintln(p.Out)
		p.Info("Some providers (e.g. Google Drive, Atlassian) do not support " +
			"automatic client registration. For those you must create an " +
			"OAuth client yourself and add its credentials to config.yaml:")
		fmt.Fprintln(p.Out)
		for _, line := range []string{
			"mcp_servers:", "  " + name + ":", "    url: " + url, "    auth: oauth", "    oauth:",
			`      client_id: "<your-oauth-client-id>"`,
			`      client_secret: "<your-oauth-client-secret>"`,
		} {
			fmt.Fprintf(p.Out, "    %s\n", line)
		}
		fmt.Fprintln(p.Out)
		p.Info("Then re-run `hermes mcp login " + name + "`.")
		return false
	}
	if len(tools) > 0 {
		p.Success(fmt.Sprintf("Authenticated — %d tool(s) available", len(tools)))
	} else {
		p.Success("Authenticated (server reported no tools)")
	}
	if adoptOAuth {
		if ok, _ := SaveMCPServer(name, entry); ok {
			p.Success(fmt.Sprintf("Saved auth: oauth for '%s' in %s/config.yaml", name, home.Display()))
		}
	}
	return true
}

func entryGetRaw(entry *pyval.Map, key string) any {
	if entry == nil {
		return nil
	}
	v, _ := entry.Get(key)
	return v
}

func cloneEntry(entry *pyval.Map) *pyval.Map {
	out := pyval.NewMap()
	if entry == nil {
		return out
	}
	for _, k := range entry.Keys {
		if v, ok := entry.Get(k); ok {
			out.Set(k, v)
		}
	}
	return out
}

func loginConnectTimeout(oauthCfg map[string]any) time.Duration {
	// Official login_connect_timeout: oauth.timeout (default 300) + headroom (~15s) floor 315s-ish.
	t := floatCfg(oauthCfg, "timeout", 300)
	if t < 60 {
		t = 60
	}
	return time.Duration((t+15)*float64(time.Second))
}

func probeHTTPWithToken(ctx context.Context, name, rawURL string, entry *pyval.Map) ([]Tool, error) {
	headers := map[string]string{}
	if entry != nil {
		if v, ok := entry.Get("headers"); ok {
			if hm, ok := v.(*pyval.Map); ok {
				for _, k := range hm.Keys {
					if hv, ok := hm.Get(k); ok && hv != nil {
						headers[k] = fmt.Sprint(hv)
					}
				}
			}
		}
	}
	tok := NewTokenStorage(name).ReadAccessToken()
	if tok != "" {
		headers["Authorization"] = "Bearer " + tok
	}
	sess, err := ConnectHTTP(ctx, Server{
		Name: name, HasURL: true, URL: rawURL, Headers: headers,
	}, nil)
	if err != nil {
		return nil, err
	}
	defer sess.Close()
	return sess.Tools, nil
}
