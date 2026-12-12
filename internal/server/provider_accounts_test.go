package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/oauth"
)

func TestProviderOAuthMatchOfficial(t *testing.T) {
	root := dashboardEnvHome(t)
	t.Setenv("HERMES_SHARED_AUTH_DIR", filepath.Join(root, "shared"))
	var suite struct {
		Providers []string
		Cases     []struct {
			Method, Suffix string
			Status         int
			Result         map[string]any
		}
	}
	b, err := os.ReadFile("testdata/dashboard_oauth.json")
	if err != nil || json.Unmarshal(b, &suite) != nil || len(suite.Cases) != 10 || len(suite.Providers) != 7 {
		t.Fatal("invalid OAuth fixture")
	}
	h := (&Server{token: fixtureToken}).Handler()
	cards := dashboardSettingsCall(h, "GET", providerOAuthPath, fixtureToken, "")
	var resp struct{ Providers []struct{ ID string } }
	if cards.Code != 200 || json.Unmarshal(cards.Body.Bytes(), &resp) != nil || len(resp.Providers) != len(suite.Providers) {
		t.Fatal("provider list")
	}
	for i, p := range resp.Providers {
		if p.ID != suite.Providers[i] {
			t.Fatal("provider order")
		}
	}
	for i, tc := range suite.Cases {
		if dashboardSettingsCall(h, tc.Method, providerOAuthPath+tc.Suffix, "", "").Code != 401 {
			t.Errorf("case %d accepts unauthenticated request", i)
		}
		r := dashboardSettingsCall(h, tc.Method, providerOAuthPath+tc.Suffix, fixtureToken, `{"session_id":"missing","code":"TESTONLY"}`)
		var got map[string]any
		if r.Code != tc.Status || json.Unmarshal(r.Body.Bytes(), &got) != nil || !reflect.DeepEqual(got, tc.Result) {
			t.Errorf("case %d mismatch (got status %d, want %d)", i, r.Code, tc.Status)
		}
	}
}

func TestProviderOAuthDeviceLogin(t *testing.T) {
	for _, how := range []string{"save", "replace", "cancel", "disconnect", "profile-recreated", "error"} {
		t.Run(how, func(t *testing.T) {
			root := dashboardEnvHome(t)
			other := seedFixtureProfile(t, "studio")
			path := filepath.Join(other, "auth.json")
			t.Setenv("HERMES_SHARED_AUTH_DIR", filepath.Join(root, "shared"))
			seed := `{"version":1,"active_provider":"openai","providers":{},"credential_pool":{"nous":[{"source":"manual","id":"manual1","priority":0}]}}`
			if how == "replace" {
				seed = `{"version":1,"active_provider":"openai","providers":{"nous":{"auth_method":"anonymous","anon_token":"TESTONLY-guest"}},"credential_pool":{"nous":[{"source":"manual","id":"manual1","priority":0},{"id":"guest","auth_method":"anonymous","priority":1}]}}`
			}
			dashboardSeed(t, path, seed)
			release := make(chan struct{})
			entered := make(chan struct{})
			var claims atomic.Int32
			client := &http.Client{Transport: dashboardProbeMock(func(r *http.Request) (*http.Response, error) {
				if r.URL.Scheme != "https" || r.URL.Host != "portal.nousresearch.com" || r.Method != "POST" {
					return nil, errors.New("unexpected target")
				}
				var body string
				status := 200
				switch r.URL.Path {
				case "/api/oauth/device/code":
					body = `{"device_code":"TESTONLY-private","user_code":"TESTONLY-public","verification_uri":"https://fixture.invalid/authorize","expires_in":120,"interval":1}`
				case "/api/oauth/token":
					if r.FormValue("device_code") != "TESTONLY-private" {
						return nil, errors.New("missing code")
					}
					close(entered)
					// A late reply may arrive after cancellation. Deliberately
					// ignore request cancellation in this simulated transport.
					select {
					case <-release:
					case <-time.After(5 * time.Second):
						return nil, errors.New("timed out")
					}
					if how == "error" {
						status = 400
						body = `{"error":"access_denied","error_description":"TESTONLY-private"}`
					} else {
						body = `{"access_token":"TESTONLY-access","refresh_token":"TESTONLY-refresh","expires_in":3600}`
					}
				case "/api/anonymous/claim":
					var payload struct{ Token string }
					if r.Header.Get("Authorization") != "Bearer TESTONLY-access" || json.NewDecoder(r.Body).Decode(&payload) != nil || payload.Token != "TESTONLY-guest" {
						return nil, errors.New("bad claim")
					}
					claims.Add(1)
					body = `{"status":"claimed","account_email":"unit@example.invalid","connectors":{"kind":"moved","moved_toolkits":["github"],"dropped_toolkits":["googledrive"]}}`
				default:
					return nil, errors.New("unexpected route")
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			s := &Server{token: fixtureToken, signins: dashboardSignIns{client: client}}
			h := s.Handler()
			call := func(method, suffix string, want int) map[string]any {
				t.Helper()
				sep := "?"
				if strings.Contains(suffix, "?") {
					sep = "&"
				}
				r := dashboardSettingsCall(h, method, providerOAuthPath+suffix+sep+"profile=studio", fixtureToken, "")
				var got map[string]any
				if r.Code != want || json.Unmarshal(r.Body.Bytes(), &got) != nil {
					t.Fatalf("unexpected HTTP %d, want %d", r.Code, want)
				}
				for _, s := range []string{"TESTONLY-private", "TESTONLY-access", "TESTONLY-refresh", "TESTONLY-guest"} {
					if strings.Contains(r.Body.String(), s) {
						t.Fatal("private OAuth data in response")
					}
				}
				return got
			}
			result := call("POST", "/nous/start", 200)
			sid, _ := result["session_id"].(string)
			if sid == "" || result["user_code"] != "TESTONLY-public" || result["flow"] != "device_code" {
				t.Fatal("missing device prompt")
			}
			select {
			case <-entered:
			case <-time.After(2 * time.Second):
				t.Fatal("poller not started")
			}
			s.signins.mu.Lock()
			done := s.signins.sessions[sid].done
			s.signins.mu.Unlock()
			poll := "/nous/poll/" + sid
			if call("GET", poll, 200)["status"] != "pending" {
				t.Fatal("poll not pending")
			}
			call("GET", "/xai-oauth/poll/"+sid, 400)
			if dashboardSettingsCall(h, "GET", providerOAuthPath+poll, fixtureToken, "").Code != 400 {
				t.Fatal("poll leaked across profiles")
			}
			if dashboardSettingsCall(h, "DELETE", providerOAuthPath+"/sessions/"+sid, fixtureToken, "").Code != 400 {
				t.Fatal("cancel leaked across profiles")
			}
			switch how {
			case "cancel":
				call("DELETE", "/sessions/"+sid, 200)
			case "disconnect":
				call("DELETE", "/nous", 200)
			case "profile-recreated":
				if os.Rename(other, other+"-old") != nil || os.Mkdir(other, 0700) != nil {
					t.Fatal("replacing temp fixture")
				}
				dashboardSeed(t, path, seed)
			}
			close(release)
			switch how {
			case "cancel", "disconnect":
				call("GET", poll, 404)
			case "error", "profile-recreated":
				if call("GET", poll+"?wait=3", 200)["status"] != "error" {
					t.Fatal("unsafe approval")
				}
			default:
				result = call("GET", poll+"?wait=3", 200)
				if result["status"] != "approved" {
					t.Fatal("approval failed")
				}
				if how == "replace" {
					view := call("GET", "/nous/handoff", 200)
					if claims.Load() != 1 || !reflect.DeepEqual(view, result["handoff_status"]) || view["state"] != "claimed" || !reflect.DeepEqual(view["lines"], []any{"Your apps moved to unit@example.invalid: GitHub.", "Reconnect in unit@example.invalid: Google Drive."}) {
						t.Fatal("guest transfer")
					}
				}
			}
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("worker still running")
			}
			saved, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			ok := how == "save" || how == "replace"
			if strings.Contains(string(saved), "TESTONLY-access") != ok {
				t.Fatal("unexpected credential state")
			}
			if ok {
				if !strings.Contains(string(saved), "manual1") || strings.Contains(string(saved), "guest") {
					t.Fatal("pool not updated")
				}
				doc, err := oauth.StoreAt(other, "").Load()
				if err != nil || doc.M["active_provider"] != "openai" {
					t.Fatal("account write changed inference provider")
				}
				cards := call("GET", "", 200)
				first := cards["providers"].([]any)[0].(map[string]any)
				if first["status"].(map[string]any)["logged_in"] != true {
					t.Fatal("login status")
				}
				call("DELETE", "/nous", 200)
				if grant, err := oauth.StoreAt(other, "").ProviderState("nous"); err != nil || grant != nil {
					t.Fatal("logout")
				}
			}
			if _, err := os.Stat(filepath.Join(root, "auth.json")); !os.IsNotExist(err) {
				t.Fatal("wrote outside requested profile")
			}
		})
	}
}
