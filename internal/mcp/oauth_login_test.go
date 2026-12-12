package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func TestSafeTokenFilename(t *testing.T) {
	if SafeTokenFilename("a/b:c") != "a_b_c" {
		t.Fatalf("got %q", SafeTokenFilename("a/b:c"))
	}
	if SafeTokenFilename("@@@") != "default" {
		t.Fatal("empty sanitize")
	}
}

func TestTokenStorageWriteAndHas(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", filepath.Join(dir, ".hermes"))
	os.MkdirAll(filepath.Join(dir, ".hermes"), 0o700)
	st := NewTokenStorage("demo-server")
	if st.HasCachedTokens() {
		t.Fatal("unexpected tokens")
	}
	if err := st.WriteTokens(map[string]any{
		"access_token": "TESTONLY-at", "token_type": "Bearer", "expires_in": 3600,
		"refresh_token": "TESTONLY-rt",
	}); err != nil {
		t.Fatal(err)
	}
	if !st.HasCachedTokens() {
		t.Fatal("missing tokens")
	}
	if st.ReadAccessToken() != "TESTONLY-at" {
		t.Fatalf("token %q", st.ReadAccessToken())
	}
	st.Remove(true)
	if st.HasCachedTokens() {
		t.Fatal("remove failed")
	}
}

// startOAuthMCPFixture serves ASM + device + token + streamable MCP on one 127.0.0.1 port.
func startOAuthMCPFixture(t *testing.T) *httpxtest.Server {
	t.Helper()
	s := httpxtest.New(t)
	var tokenHits atomic.Int32
	base := s.URL
	s.Handle("GET", "/.well-known/oauth-authorization-server", httpxtest.JSON(200, map[string]any{
		"issuer":                        base,
		"device_authorization_endpoint": base + "/device",
		"token_endpoint":                base + "/token",
		"registration_endpoint":         base + "/register",
		"grant_types_supported":         []any{"urn:ietf:params:oauth:grant-type:device_code", "refresh_token"},
	}))
	s.Handle("POST", "/register", httpxtest.JSON(201, map[string]any{
		"client_id":                  "TESTONLY-client",
		"token_endpoint_auth_method": "none",
		"redirect_uris":              []any{"http://127.0.0.1/callback"},
	}))
	s.Handle("POST", "/device", httpxtest.JSON(200, map[string]any{
		"device_code": "TESTONLY-device", "user_code": "TEST-CODE",
		"verification_uri": base + "/verify", "interval": 1, "expires_in": 60,
	}))
	s.Handle("POST", "/token", httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		n := tokenHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]any{"error": "authorization_pending"})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"access_token": "TESTONLY-access", "refresh_token": "TESTONLY-refresh",
			"token_type": "Bearer", "expires_in": 3600,
		})
	}))
	s.Handle("GET", "/mcp", httpxtest.Status(401))
	s.Handle("POST", "/mcp", httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer TESTONLY-access") {
			w.WriteHeader(401)
			io.WriteString(w, `{"error":"unauthorized"}`)
			return
		}
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.Unmarshal(rec.Body, &req)
		if r.Header.Get("Mcp-Session-Id") == "" && req.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "TESTONLY-sess")
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{
					"protocolVersion": HandshakeProtocolVersion,
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]any{"name": "oauth-fixture", "version": "0"},
				},
			})
		case "notifications/initialized":
			w.WriteHeader(202)
		case "tools/list":
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{"tools": []map[string]any{
					{"name": "ping", "description": "ping", "inputSchema": map[string]any{"type": "object"}},
				}},
			})
		default:
			w.WriteHeader(400)
		}
	}))
	return s
}

func TestLoginDeviceAndReauthSuccess(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	hh := filepath.Join(dir, ".hermes")
	t.Setenv("HERMES_HOME", hh)
	os.MkdirAll(hh, 0o700)

	s := startOAuthMCPFixture(t)
	entry := pyval.NewMap()
	entry.Set("url", s.URL+"/mcp")
	entry.Set("auth", "oauth")
	oauth := pyval.NewMap()
	oauth.Set("flow", "device")
	oauth.Set("timeout", 30)
	entry.Set("oauth", oauth)

	var buf strings.Builder
	ok := ReauthOAuthServer("demo", entry, "device", ReauthPrinter{Out: &buf, ErrOut: io.Discard})
	if !ok {
		t.Fatalf("reauth failed:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), "Authenticated — 1 tool(s) available") {
		t.Fatalf("stdout:\n%s", buf.String())
	}
	if !OAuthTokensPresent("demo") {
		t.Fatal("tokens missing")
	}
	tok := NewTokenStorage("demo").ReadAccessToken()
	if tok != "TESTONLY-access" {
		t.Fatalf("access token %q", tok)
	}
}

func TestReauthRefuseNonOAuth(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", filepath.Join(dir, ".hermes"))
	os.MkdirAll(filepath.Join(dir, ".hermes"), 0o700)
	entry := pyval.NewMap()
	entry.Set("url", "http://127.0.0.1:1/mcp")
	entry.Set("auth", "bearer")
	h := pyval.NewMap()
	h.Set("Authorization", "Bearer TESTONLY-x")
	entry.Set("headers", h)
	var buf strings.Builder
	ok := ReauthOAuthServer("bearer", entry, "device", ReauthPrinter{Out: &buf})
	if ok {
		t.Fatal("expected refuse")
	}
	if !strings.Contains(buf.String(), "not configured for OAuth (auth=bearer)") {
		t.Fatalf("%s", buf.String())
	}
}

func TestLoginDeviceNetworkFail(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", filepath.Join(dir, ".hermes"))
	os.MkdirAll(filepath.Join(dir, ".hermes"), 0o700)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := LoginDevice(ctx, "dead", "http://127.0.0.1:1/mcp", map[string]any{"timeout": 5}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "Device OAuth network request failed") {
		t.Fatalf("err=%v", err)
	}
}
