package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/version"
)

func gatewayRegistryCall(c *WebappConnections, method, suffix, token string, body gatewayRecord) *httptest.ResponseRecorder {
	data := ""
	if body != nil {
		b, _ := json.Marshal(body)
		data = string(b)
	}
	req := httptest.NewRequest(method, WebappConnectionsPath+suffix, strings.NewReader(data))
	req.Host = c.addr
	if token != "" {
		req.Header.Set(SessionHeaderName, token)
	}
	rec := httptest.NewRecorder()
	c.ServeHTTP(rec, req)
	return rec
}

func gatewayRegistryFixture(t *testing.T) (string, *WebappConnections) {
	t.Helper()
	root := dashboardEnvHome(t)
	profile := seedFixtureProfile(t, "fixture")
	c := NewWebappConnections(profile, "127.0.0.1:9231", func(v string) bool { return v == fixtureToken })
	c.client = &http.Client{Transport: dashboardProbeMock(func(*http.Request) (*http.Response, error) {
		t.Error("unexpected network request")
		return nil, fmt.Errorf("offline fixture")
	})}
	return root, c
}

func TestWebappGatewayConnectionsOfficial(t *testing.T) {
	root, c := gatewayRegistryFixture(t)
	var cases []struct {
		Method, Suffix string
		Body, Response gatewayRecord
		Code, Revision int
	}
	b, err := os.ReadFile("testdata/gateway_connections.json")
	if err != nil || json.Unmarshal(b, &cases) != nil || len(cases) != 28 {
		t.Fatal("incomplete fixture")
	}
	for i, tc := range cases {
		if gatewayRegistryCall(c, tc.Method, tc.Suffix, "", tc.Body).Code != 401 {
			t.Fatalf("anonymous request %d accepted", i)
		}
		var body gatewayRecord
		if tc.Method == "POST" {
			body = tc.Body
		}
		resp := gatewayRegistryCall(c, tc.Method, tc.Suffix, fixtureToken, body)
		if strings.Contains(resp.Body.String(), "TESTONLY") {
			t.Fatalf("case %d disclosed a credential", i)
		}
		// The fixture checkout does not have the installer's build metadata.
		if tc.Suffix == "/local/test" {
			tc.Response["version"] = version.Version
		}
		var got gatewayRecord
		if resp.Code != tc.Code || json.Unmarshal(resp.Body.Bytes(), &got) != nil || !reflect.DeepEqual(got, tc.Response) {
			t.Errorf("case %d %s %s mismatch, status %d (want %d)", i, tc.Method, tc.Suffix, resp.Code, tc.Code)
		}
		path := filepath.Join(root, savedGatewayName)
		doc, _, err := readGatewayDoc(path)
		rev, _ := doc["revision"].(float64)
		if err != nil || int(rev) != tc.Revision {
			t.Errorf("case %d revision %v (want %v)", i, rev, tc.Revision)
		}
		if rev > 0 {
			st, _ := os.Stat(path)
			if st == nil || st.Mode().Perm() != 0600 {
				t.Fatal("registry permissions")
			}
		}
	}
}

func TestWebappGatewayRegistryTransactions(t *testing.T) {
	root, c := gatewayRegistryFixture(t)
	path := filepath.Join(root, savedGatewayName)
	dashboardSeed(t, path, "broken")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			payload := gatewayRecord{"kind": "cloud", "label": fmt.Sprintf("Studio %d", i), "url": fmt.Sprintf("https://%d.fixture.invalid", i)}
			if gatewayRegistryCall(c, "POST", "", fixtureToken, payload).Code != 200 {
				t.Errorf("write %d", i)
			}
		}()
	}
	wg.Wait()
	backups, _ := filepath.Glob(path + ".corrupt-*")
	if len(backups) != 1 {
		t.Fatal("corrupt registry not kept")
	}
	old, err := os.ReadFile(backups[0])
	if err != nil || string(old) != "broken" {
		t.Fatal("invalid backup")
	}
	raw, _, err := readGatewayDoc(path)
	if err != nil || raw["revision"] != float64(8) || len(raw["connections"].([]any)) != 9 {
		t.Fatal("overlapping writes lost data")
	}
	// Desktop's encrypted import can only be decrypted by Desktop.
	dashboardSeed(t, path, `{"importedFrom":["fixture"],"connections":[{"id":"office","kind":"remote","label":"Office","url":"https://office.invalid","token":{"encoding":"safeStorage","value":"TESTONLY-opaque"},"headers":{"X-Unit":"TESTONLY-secret"}}]}`)
	payload := gatewayRecord{"id": "office", "kind": "remote", "label": "New name"}
	r := gatewayRegistryCall(c, "POST", "", fixtureToken, payload)
	if r.Code != 200 || strings.Contains(r.Body.String(), "TESTONLY") {
		t.Fatal("encrypted token handling")
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "TESTONLY-opaque") || !strings.Contains(string(data), "importedFrom") {
		t.Fatal("lost an opaque import")
	}
	payload["url"] = "https://changed.invalid"
	if gatewayRegistryCall(c, "POST", "", fixtureToken, payload).Code != 400 {
		t.Fatal("rebound previous token")
	}
	payload["token"] = "TESTONLY-replacement"
	if gatewayRegistryCall(c, "POST", "", fixtureToken, payload).Code != 200 {
		t.Fatal("replacement refused")
	}
	saved, _ := os.ReadFile(path)
	if strings.Contains(string(saved), "TESTONLY-secret") {
		t.Fatal("rebound old headers")
	}
	target := filepath.Join(root, "outside.json")
	dashboardSeed(t, target, "{}")
	if os.Rename(path, path+".saved") != nil || os.Symlink(target, path) != nil {
		t.Fatal("fixture symlink")
	}
	if gatewayRegistryCall(c, "POST", "", fixtureToken, payload).Code != 503 {
		t.Fatal("followed symlink")
	}
	if b, _ := os.ReadFile(target); string(b) != "{}" {
		t.Fatal("modified symlink target")
	}
}

func TestWebappGatewayOAuthAndProbe(t *testing.T) {
	for _, action := range []string{"complete", "callback", "logout-in-flight", "moved-in-flight", "browser-revoked"} {
		t.Run(action, func(t *testing.T) {
			root, c := gatewayRegistryFixture(t)
			var challenge string
			var redeemed, probed atomic.Int32
			call := func(method, suffix string, body gatewayRecord, want int) gatewayRecord {
				t.Helper()
				resp := gatewayRegistryCall(c, method, suffix, fixtureToken, body)
				var out gatewayRecord
				if strings.Contains(resp.Body.String(), "TESTONLY") || resp.Code != want || json.Unmarshal(resp.Body.Bytes(), &out) != nil {
					t.Fatalf("unexpected %s %s response %d (want %d)", method, suffix, resp.Code, want)
				}
				return out
			}
			c.client = &http.Client{Transport: dashboardProbeMock(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "remote.invalid" || r.Header.Get("X-Unit") != "TESTONLY-extra" || r.Header.Get("Cookie") != "" {
					t.Error("credential binding")
				}
				var payload string
				switch r.URL.Path {
				case "/api/status":
					if auth := r.Header.Get("Authorization"); auth != "" {
						if auth != "Bearer TESTONLY-access" {
							t.Error("probe used wrong grant")
						}
						probed.Add(1)
					}
					payload = `{"auth_flows":["native_pkce"],"version":"1.2.3"}`
				case "/auth/native/token":
					redeemed.Add(1)
					var data map[string]string
					if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&data) != nil || data["code"] != "TESTONLY-code" || oauth.PKCECodeChallenge(data["code_verifier"]) != challenge {
						t.Error("PKCE exchange")
					}
					switch action {
					case "logout-in-flight":
						call("DELETE", "/remote/oauth", nil, 200)
					case "moved-in-flight":
						call("POST", "", gatewayRecord{"kind": "cloud", "id": "remote", "label": "Remote", "url": "https://other.invalid"}, 200)
					case "browser-revoked":
						c.Revoke()
					}
					payload = `{"access_token":"TESTONLY-access","refresh_token":"TESTONLY-refresh","expires_at":2900000000,"provider":"unit","user_id":"account"}`
				default:
					t.Error("unexpected remote request")
				}
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(payload))}, nil
			})}
			call("POST", "", gatewayRecord{"kind": "cloud", "label": "Remote", "url": "https://remote.invalid", "headers": gatewayRecord{"X-Unit": "TESTONLY-extra", "Cookie": "ignored"}}, 200)
			start := call("POST", "/remote/oauth/start", gatewayRecord{"provider": "unit"}, 200)
			if !reflect.DeepEqual(start, call("POST", "/remote/oauth/start", nil, 200)) {
				t.Fatal("duplicate sign-in")
			}
			if call("GET", "/remote/oauth", nil, 200)["pending"] != true {
				t.Fatal("missing pending state")
			}
			u, _ := url.Parse(gatewayText(start["authorizeUrl"]))
			q := u.Query()
			challenge = q.Get("code_challenge")
			if challenge == "" || u.Path != "/auth/native/authorize" || q.Get("provider") != "unit" || q.Get("code_challenge_method") != "S256" || q.Get("redirect_uri") != "http://"+c.addr+WebappConnectionCallback {
				t.Fatal("authorization request")
			}
			callback := q.Get("redirect_uri") + "?code=TESTONLY-code&state=" + q.Get("state")
			input := gatewayRecord{"url": callback}
			call("POST", "/other/oauth/complete", input, 400)
			if action == "callback" {
				r := httptest.NewRequest("GET", strings.TrimPrefix(callback, "http://"+c.addr), nil)
				r.Host = c.addr
				w := httptest.NewRecorder()
				c.ServeHTTP(w, r)
				if w.Code != 200 || strings.Contains(w.Body.String(), "TESTONLY") || !strings.Contains(w.Body.String(), "Signed in") {
					t.Fatal("callback response")
				}
			} else {
				code := 502
				if action == "complete" {
					code = 200
				}
				call("POST", "/remote/oauth/complete", input, code)
			}
			call("POST", "/remote/oauth/complete", input, 502)
			if redeemed.Load() != 1 {
				t.Fatal("authorization code replay")
			}
			status := call("GET", "/remote/oauth", nil, 200)
			ok := action == "complete" || action == "callback"
			if status["signedIn"] != ok || status["pending"] != false {
				t.Fatal("login status")
			}
			if ok {
				if call("POST", "/remote/test", nil, 200)["version"] != "1.2.3" || probed.Load() != 1 {
					t.Fatal("probe")
				}
				if action == "callback" {
					call("POST", "", gatewayRecord{"kind": "cloud", "id": "remote", "label": "Remote", "url": "https://new.invalid"}, 200)
				} else {
					call("DELETE", "/remote/oauth", nil, 200)
				}
				if call("GET", "/remote/oauth", nil, 200)["signedIn"] != false {
					t.Fatal("stale login")
				}
				body, err := os.ReadFile(filepath.Join(root, savedGatewayTokens))
				if err != nil || strings.Contains(string(body), "TESTONLY") {
					t.Fatal("stale credential on disk")
				}
			}
		})
	}
}
