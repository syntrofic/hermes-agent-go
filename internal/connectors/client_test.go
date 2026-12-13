package connectors

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func opaqueToken(subject string) string {
	payload, _ := json.Marshal(map[string]any{"sub": subject})
	return "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(payload) + ".signature"
}

func directClient(t *testing.T, portal, gateway, token string) *Client {
	t.Helper()
	return &Client{ctx: context.Background(), Config: Config{Home: t.TempDir(), Portal: strings.TrimRight(portal, "/"), Gateway: strings.TrimRight(gateway, "/"), Token: token, HTTP: &http.Client{Timeout: 5 * time.Second}, Now: func() time.Time { return time.Now() }}}
}

func TestRequestsAreSanitizedAndNeverFollowRedirects(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path == "/api/v1/connectors/accounts" {
			if got := r.Header.Get("Authorization"); got != "Bearer TESTONLY-token" {
				t.Errorf("authorization = %q", got)
			}
			w.Header().Set("Location", "https://evil.example/steal")
			w.WriteHeader(http.StatusFound)
			_, _ = fmt.Fprint(w, `{"code":"invalid_token","message":"TESTONLY-token"}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"connectors":[]}`)
	}))
	defer server.Close()
	client := directClient(t, server.URL, server.URL, "TESTONLY-token")
	client.HTTP.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	_, err := client.Catalog(true)
	if err != nil || requests != 1 {
		t.Fatalf("public catalog = %v, requests=%d", err, requests)
	}
	_, err = client.Accounts()
	if err == nil || requests != 2 {
		t.Fatalf("account request = %v, requests=%d", err, requests)
	}
	failure := statusError(err)
	if failure == nil || failure.Status != http.StatusFound || strings.Contains(err.Error(), "TESTONLY") {
		t.Fatalf("redirect failure = %#v", err)
	}
}

func TestErrorParsingOmitsVendorBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = fmt.Fprint(w, `{"code":"rate_limited","message":"secret-token-value"}`)
	}))
	defer server.Close()
	client := directClient(t, server.URL, server.URL, "TESTONLY-token")
	_, err := client.Accounts()
	failure := statusError(err)
	if failure == nil || failure.Code != "rate_limited" || failure.RetryAfter != 7*time.Second {
		t.Fatalf("parsed failure = %#v", failure)
	}
	if strings.Contains(err.Error(), "secret-token-value") {
		t.Fatalf("error leaked vendor body: %v", err)
	}
}

func TestCatalogAndAccountWireProjection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/connectors/catalog/public":
			_, _ = fmt.Fprint(w, `{"connectors":[{"slug":"gmail","name":"Gmail","description":"Mail","category":"email","logoUrl":null}]}`)
		case "/api/v1/connectors/accounts":
			_, _ = fmt.Fprint(w, `{"accounts":[{"connectionId":"ca_1","connector":"gmail","status":"active","statusReason":null,"label":"Work","alias":"work","active":true,"disabled":true,"createdAt":"2026-01-01","updatedAt":"2026-01-02"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := directClient(t, server.URL, server.URL, "")
	rows, err := client.Catalog(true)
	if err != nil || len(rows) != 1 || rows[0].Slug != "gmail" {
		t.Fatalf("catalog = %#v, %v", rows, err)
	}
	client.Token = "TESTONLY-token"
	accounts, err := client.Accounts()
	if err != nil || len(accounts) != 1 || accounts[0].ConnectionID != "ca_1" || !accounts[0].Disabled || accounts[0].Alias == nil || *accounts[0].Alias != "work" {
		t.Fatalf("accounts = %#v, %v", accounts, err)
	}
	raw, err := json.Marshal(accounts)
	if err != nil || !strings.Contains(string(raw), `"connection_id":"ca_1"`) || !strings.Contains(string(raw), `"created_at":"2026-01-01"`) {
		t.Fatalf("account projection = %s, %v", raw, err)
	}
}

func TestGatewayPaginationAndConnectionStart(t *testing.T) {
	var cursor string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/connectors":
			if r.URL.Query().Get("cursor") == "" {
				cursor = "next page"
				_, _ = fmt.Fprint(w, `{"items":[{"connector":"gmail"}],"nextCursor":"next page"}`)
			} else {
				_, _ = fmt.Fprint(w, `{"items":[{"connector":"notion"}],"nextCursor":""}`)
			}
		case r.Method == http.MethodPost && r.URL.Path == "/v1/connectors/connections":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["connectionId"] != "ca_repair" || body["reinitiate"] != true {
				t.Errorf("connection body = %#v", body)
			}
			_, _ = fmt.Fprint(w, `{"results":[{"connector":"gmail","status":"initiated","connectUrl":"https://connect.example/gmail","connectionId":"ca_new","alias":"work"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := directClient(t, server.URL, server.URL, "TESTONLY-token")
	rows, err := client.ListConnectors()
	if err != nil || len(rows) != 2 || cursor != "next page" {
		t.Fatalf("connectors = %#v, %v, cursor=%q", rows, err, cursor)
	}
	if rows[0].GatewayDisabledTools == nil {
		t.Fatal("disabled tools must be an empty array")
	}
	reply, err := client.StartConnections("op_1", []string{"gmail"}, true, "", "ca_repair")
	if err != nil || len(reply.Results) != 1 || reply.Results[0].ConnectURL != "https://connect.example/gmail" {
		t.Fatalf("connection reply = %#v, %v", reply, err)
	}
}

func TestProfileRootResolutionAndConnectorDisable(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "profiles", "work")
	if err := os.MkdirAll(profile, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "config.yaml"), []byte("tools:\n  connectors: false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewClient(context.Background(), profile, ""); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("disabled connectors = %v", err)
	}
	if err := os.WriteFile(filepath.Join(profile, "config.yaml"), []byte("tools:\n  connectors:\n    enabled: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONNECTOR_GATEWAY_URL", "https://connector-gateway.example")
	client, err := NewClient(context.Background(), profile, "")
	if err != nil {
		t.Fatal(err)
	}
	if client.Root != root {
		t.Fatalf("profile root = %q, want %q", client.Root, root)
	}
	t.Setenv("HERMES_PORTAL_BASE_URL", "https://launch-secret.example")
	t.Setenv("TOOL_GATEWAY_USER_TOKEN", "TESTONLY-launch-token")
	if client.env("HERMES_PORTAL_BASE_URL") != "" || client.Token != "" {
		t.Fatalf("named profile inherited launch secrets: portal=%q token=%q", client.Portal, client.Token)
	}
}

func TestAccountRenameRemoveAndPolicyWire(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/connectors/accounts/ca_1":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["alias"] != "work" {
				t.Errorf("rename body = %#v", body)
			}
			_, _ = fmt.Fprint(w, `{"connectionId":"ca_1","connector":"gmail","status":"active","statusReason":"ready","label":"Work","alias":"work","active":true,"createdAt":"2026-01-01","updatedAt":"2026-01-02"}`)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/connectors/accounts/ca_1":
			_, _ = fmt.Fprint(w, `{"connectionId":"ca_1","connector":"gmail","status":"removed"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/connectors/policy":
			_, _ = fmt.Fprint(w, `{"layers":[{"kind":"member","revision":"r1","body":{"mode":"allow","connectors":["gmail"],"tools":{},"tags":null}}],"effective":{"version":1,"revision":"r1","issuedAtMs":123,"mode":"allow","connectors":["gmail"],"tools":{},"tags":null}}`)
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/connectors/policy":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["expectedRevision"] != "r1" || body["scope"] != "member" {
				t.Errorf("policy body = %#v", body)
			}
			_, _ = fmt.Fprint(w, `{"revision":"r2","effective":{"version":1,"revision":"r2","issuedAtMs":124,"mode":"allow","connectors":["gmail"],"tools":{},"tags":null}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := directClient(t, server.URL, server.URL, "TESTONLY-token")
	account, err := client.RenameAccount("ca_1", "work")
	if err != nil || account.ConnectionID != "ca_1" || account.StatusReason == nil || *account.StatusReason != "ready" {
		t.Fatalf("renamed account = %#v, %v", account, err)
	}
	removed, err := client.RemoveAccount("ca_1")
	if err != nil || removed.ConnectionID != "ca_1" || removed.Status != "removed" {
		t.Fatalf("removed account = %#v, %v", removed, err)
	}
	policy, err := client.Policy()
	if err != nil || len(policy.Layers) != 1 || policy.Effective["issued_at_ms"] != float64(123) {
		t.Fatalf("policy = %#v, %v", policy, err)
	}
	written, err := client.SetPolicy(map[string]any{"scope": "member", "connectors": []string{"gmail"}, "tools": map[string]any{}, "expectedRevision": "r1"})
	if err != nil || written["revision"] != "r2" {
		t.Fatalf("written policy = %#v, %v", written, err)
	}
	if len(calls) != 4 {
		t.Fatalf("account and policy calls = %#v", calls)
	}
}
