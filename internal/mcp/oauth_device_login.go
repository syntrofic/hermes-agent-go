package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/httpx"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const deviceGrant = oauth.DeviceCodeGrantType

// OAuthCFG extracts the oauth: map from a server entry (may be nil).
func OAuthCFG(entry *pyval.Map) map[string]any {
	if entry == nil {
		return map[string]any{}
	}
	v, ok := entry.Get("oauth")
	if !ok || v == nil {
		return map[string]any{}
	}
	switch m := v.(type) {
	case *pyval.Map:
		out := map[string]any{}
		for _, k := range m.Keys {
			if ev, ok := m.Get(k); ok {
				out[k] = ev
			}
		}
		return out
	case map[string]any:
		return m
	default:
		return map[string]any{}
	}
}

func strCfg(cfg map[string]any, key string) string {
	v, ok := cfg[key]
	if !ok || v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func floatCfg(cfg map[string]any, key string, def float64) float64 {
	v, ok := cfg[key]
	if !ok || v == nil {
		return def
	}
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case json.Number:
		f, err := n.Float64()
		if err == nil {
			return f
		}
	case string:
		var f float64
		if _, err := fmt.Sscanf(n, "%f", &f); err == nil {
			return f
		}
	}
	return def
}

// LoginDevice is official tools.mcp.oauth_device.login_device (simplified discovery + DCR + poll).
// Uses internal/httpx for all HTTP and oauth.PollDeviceToken for the token poll loop.
// On success writes client info, metadata, and tokens under mcp-tokens/.
func LoginDevice(ctx context.Context, name, serverURL string, oauthCfg map[string]any, stderr io.Writer) error {
	if oauthCfg == nil {
		oauthCfg = map[string]any{}
	}
	cl, err := httpx.New(httpx.Options{
		Timeout:        15 * time.Second,
		ConnectTimeout: 5 * time.Second,
		MaxBodyBytes:   httpx.DefaultMaxBodyBytes,
		CapLabel:       "MCP",
		UserAgent:      strCfg(oauthCfg, "user_agent"),
		NoProxyEnv:     true,
	})
	if err != nil {
		return fmt.Errorf("Device OAuth network request failed")
	}
	meta, authServerURL, err := discoverDeviceMetadata(ctx, cl, serverURL)
	if err != nil {
		if isNetish(err) {
			return fmt.Errorf("Device OAuth network request failed")
		}
		return err
	}
	clientInfo, err := registerDeviceClient(ctx, cl, meta, oauthCfg, authServerURL)
	if err != nil {
		if isNetish(err) {
			return fmt.Errorf("Device OAuth network request failed")
		}
		return err
	}
	clientID := strCfg(clientInfo, "client_id")
	if clientID == "" {
		return fmt.Errorf("Device OAuth response has invalid fields")
	}
	resource := serverURL
	deviceEP := strCfg(meta, "device_authorization_endpoint")
	tokenEP := strCfg(meta, "token_endpoint")
	if deviceEP == "" || tokenEP == "" {
		return fmt.Errorf("Server does not advertise device authorization; use --flow browser if supported")
	}
	form := url.Values{}
	form.Set("client_id", clientID)
	form.Set("resource", resource)
	if scope := strCfg(oauthCfg, "scope"); scope != "" {
		form.Set("scope", scope)
	}
	if secret := strCfg(oauthCfg, "client_secret"); secret != "" {
		form.Set("client_secret", secret)
	} else if secret := strCfg(clientInfo, "client_secret"); secret != "" {
		form.Set("client_secret", secret)
	}
	req, err := cl.NewRequest(ctx, http.MethodPost, deviceEP, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("Device OAuth network request failed")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := cl.Do(req)
	if err != nil {
		return fmt.Errorf("Device OAuth network request failed")
	}
	defer resp.Body.Close()
	authz, err := readJSONObject(resp, "Device authorization")
	if err != nil {
		return err
	}
	deviceCode := strCfg(authz, "device_code")
	userCode := strCfg(authz, "user_code")
	verification := strCfg(authz, "verification_uri")
	if deviceCode == "" || userCode == "" || verification == "" {
		return fmt.Errorf("Device authorization is missing required fields")
	}
	interval := floatCfg(authz, "interval", 5)
	if interval <= 0 {
		return fmt.Errorf("Device authorization has invalid interval")
	}
	expiresIn := floatCfg(authz, "expires_in", 300)
	if expiresIn <= 0 {
		return fmt.Errorf("Device authorization has invalid expires_in")
	}
	timeout := floatCfg(oauthCfg, "timeout", 300)
	if expiresIn > timeout {
		expiresIn = timeout
	}
	if stderr != nil {
		fmt.Fprintf(stderr, "\n  MCP OAuth: open %s on any device.\n  Code: %s\n  Waiting for approval...\n\n", verification, userCode)
	}
	tokenForm := url.Values{}
	tokenForm.Set("client_id", clientID)
	tokenForm.Set("device_code", deviceCode)
	tokenForm.Set("grant_type", deviceGrant)
	tokenForm.Set("resource", resource)
	if secret := strCfg(oauthCfg, "client_secret"); secret != "" {
		tokenForm.Set("client_secret", secret)
	} else if secret := strCfg(clientInfo, "client_secret"); secret != "" {
		tokenForm.Set("client_secret", secret)
	}
	tokens, err := oauth.PollDeviceToken(oauth.DevicePollOptions{
		ExpiresIn:    int(expiresIn),
		PollInterval: int(interval + 0.999), // ceil-ish to int seconds for tiny intervals
		Post: func() (*http.Response, error) {
			r, err := cl.NewRequest(ctx, http.MethodPost, tokenEP, strings.NewReader(tokenForm.Encode()))
			if err != nil {
				return nil, err
			}
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			return cl.Do(r)
		},
		ValidateSuccess: func(m map[string]any) error {
			if strCfg(m, "access_token") == "" {
				return fmt.Errorf("Device token response has no access token")
			}
			return nil
		},
		OnNonJSONError: func(r *http.Response) error {
			return fmt.Errorf("Device authorization failed: HTTP %d", r.StatusCode)
		},
		OnError: func(r *http.Response, m map[string]any) error {
			errCode := strCfg(m, "error")
			safe := errCode
			if safe != "access_denied" && safe != "expired_token" {
				safe = fmt.Sprintf("HTTP %d", r.StatusCode)
			}
			return fmt.Errorf("Device authorization failed: %s", safe)
		},
		OnTimeout: func() error {
			return fmt.Errorf("Device authorization expired before approval; run login again")
		},
	})
	if err != nil {
		if isNetish(err) {
			return fmt.Errorf("Device OAuth network request failed")
		}
		return err
	}
	if scope := strCfg(oauthCfg, "scope"); scope != "" && strCfg(tokens, "scope") == "" {
		tokens["scope"] = scope
	}
	storage := NewTokenStorage(name)
	issuer := authServerURL
	if issuer == "" {
		issuer = strCfg(meta, "issuer")
	}
	storage.BoundIssuer = issuer
	if err := storage.WriteClientInfo(clientInfo); err != nil {
		return err
	}
	if err := storage.WriteMeta(meta); err != nil {
		return err
	}
	tokens["hermes_server"], tokens["hermes_resource"] = name, serverURL
	if err := storage.WriteTokens(tokens); err != nil {
		return err
	}
	return nil
}

func isNetish(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "connection refused") ||
		strings.Contains(s, "connect:") ||
		strings.Contains(s, "dial tcp") ||
		strings.Contains(s, "i/o timeout") ||
		strings.Contains(s, "network is unreachable") ||
		strings.Contains(s, "no such host") ||
		strings.Contains(s, "EOF") ||
		strings.Contains(s, "httpx")
}

func discoverDeviceMetadata(ctx context.Context, cl *httpx.Client, serverURL string) (meta map[string]any, authServerURL string, err error) {
	// Probe the resource (may 401); ignore body — mirrors login_device._discover start.
	if req, e := cl.NewRequest(ctx, http.MethodGet, serverURL, nil); e == nil {
		if resp, e := cl.Do(req); e == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	}
	u, err := url.Parse(serverURL)
	if err != nil {
		return nil, "", fmt.Errorf("Device OAuth network request failed")
	}
	origin := u.Scheme + "://" + u.Host
	prmCandidates := []string{
		origin + "/.well-known/oauth-protected-resource" + u.Path,
		origin + "/.well-known/oauth-protected-resource",
	}
	var authServers []string
	for _, p := range prmCandidates {
		req, e := cl.NewRequest(ctx, http.MethodGet, p, nil)
		if e != nil {
			continue
		}
		resp, e := cl.Do(req)
		if e != nil {
			continue
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			continue
		}
		var prm map[string]any
		if json.Unmarshal(body, &prm) != nil {
			continue
		}
		if arr, ok := prm["authorization_servers"].([]any); ok {
			for _, a := range arr {
				authServers = append(authServers, strings.TrimRight(fmt.Sprint(a), "/"))
			}
		}
		if len(authServers) > 0 {
			break
		}
	}
	if len(authServers) == 0 {
		authServers = []string{""} // fall through to origin ASM
	}
	var failures []string
	for _, as := range authServers {
		m, e := fetchDeviceASM(ctx, cl, origin, serverURL, as)
		if e != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", as, e))
			continue
		}
		return m, as, nil
	}
	if len(failures) == 1 {
		return nil, "", fmt.Errorf("%s", strings.TrimPrefix(failures[0], ": "))
	}
	return nil, "", fmt.Errorf("No advertised authorization server supports device login: %s", strings.Join(failures, "; "))
}

func fetchDeviceASM(ctx context.Context, cl *httpx.Client, origin, serverURL, authServerURL string) (map[string]any, error) {
	var urls []string
	if authServerURL == "" {
		urls = []string{
			origin + "/.well-known/oauth-authorization-server",
			origin + "/.well-known/openid-configuration",
		}
	} else {
		as := strings.TrimRight(authServerURL, "/")
		asu, err := url.Parse(as)
		if err != nil {
			return nil, err
		}
		asOrigin := asu.Scheme + "://" + asu.Host
		urls = []string{
			asOrigin + "/.well-known/oauth-authorization-server" + asu.Path,
			asOrigin + "/.well-known/oauth-authorization-server",
			asOrigin + "/.well-known/openid-configuration",
			as + "/.well-known/oauth-authorization-server",
		}
	}
	_ = serverURL
	var last error
	for _, u := range urls {
		req, err := cl.NewRequest(ctx, http.MethodGet, u, nil)
		if err != nil {
			last = err
			continue
		}
		resp, err := cl.Do(req)
		if err != nil {
			last = err
			continue
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == 404 {
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			last = fmt.Errorf("OAuth metadata failed (HTTP %d)", resp.StatusCode)
			continue
		}
		var data map[string]any
		if json.Unmarshal(body, &data) != nil || data == nil {
			last = fmt.Errorf("OAuth metadata: invalid JSON response")
			continue
		}
		if strCfg(data, "device_authorization_endpoint") == "" {
			return nil, fmt.Errorf("Server does not advertise device authorization; use --flow browser if supported")
		}
		if grants, ok := data["grant_types_supported"].([]any); ok {
			okGrant := false
			for _, g := range grants {
				if fmt.Sprint(g) == deviceGrant {
					okGrant = true
					break
				}
			}
			if !okGrant {
				return nil, fmt.Errorf("Server does not advertise the device_code grant")
			}
		}
		return data, nil
	}
	if last != nil {
		return nil, last
	}
	return nil, fmt.Errorf("No OAuth authorization server metadata found")
}

func registerDeviceClient(ctx context.Context, cl *httpx.Client, meta, cfg map[string]any, authServerURL string) (map[string]any, error) {
	if id := strCfg(cfg, "client_id"); id != "" {
		out := map[string]any{
			"client_id":                  id,
			"token_endpoint_auth_method": "none",
			"redirect_uris":              []any{"http://127.0.0.1/callback"},
		}
		if s := strCfg(cfg, "client_secret"); s != "" {
			out["client_secret"] = s
			out["token_endpoint_auth_method"] = "client_secret_post"
		}
		issuer := authServerURL
		if issuer == "" {
			issuer = strCfg(meta, "issuer")
		}
		out["issuer"] = issuer
		return out, nil
	}
	regEP := strCfg(meta, "registration_endpoint")
	if regEP == "" {
		return nil, fmt.Errorf("Server has no registration endpoint; configure oauth.client_id (and client_secret if required)")
	}
	body := map[string]any{
		"client_name":                "Hermes Agent",
		"redirect_uris":              []any{"http://127.0.0.1/callback"},
		"grant_types":                []any{deviceGrant, "refresh_token"},
		"response_types":             []any{},
		"token_endpoint_auth_method": "none",
	}
	if scope := strCfg(cfg, "scope"); scope != "" {
		body["scope"] = scope
	}
	raw, _ := json.Marshal(body)
	req, err := cl.NewRequest(ctx, http.MethodPost, regEP, strings.NewReader(string(raw)))
	if err != nil {
		return nil, fmt.Errorf("Device OAuth network request failed")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := cl.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Device OAuth network request failed")
	}
	defer resp.Body.Close()
	data, err := readJSONObject(resp, "Client registration")
	if err != nil {
		return nil, err
	}
	issuer := authServerURL
	if issuer == "" {
		issuer = strCfg(meta, "issuer")
	}
	data["issuer"] = issuer
	if strCfg(data, "client_secret") != "" && (strCfg(data, "token_endpoint_auth_method") == "" || strCfg(data, "token_endpoint_auth_method") == "none") {
		data["token_endpoint_auth_method"] = "client_secret_post"
	}
	return data, nil
}

func readJSONObject(resp *http.Response, label string) (map[string]any, error) {
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("Device OAuth network request failed")
	}
	var data map[string]any
	if json.Unmarshal(body, &data) != nil || data == nil {
		return nil, fmt.Errorf("%s: invalid JSON response", label)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s failed (HTTP %d)", label, resp.StatusCode)
	}
	return data, nil
}
