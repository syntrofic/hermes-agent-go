package server

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/modelpicker"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
)

func dashboardEnvHome(t *testing.T) string {
	root := p10bHome(t)
	t.Setenv("HERMES_MANAGED", "")
	t.Setenv("HERMES_MANAGED_DIR", filepath.Join(root, "managed"))
	return root
}
func TestDashboardEnvMatchOfficial(t *testing.T) {
	root := dashboardEnvHome(t)
	h := (&Server{token: fixtureToken}).Handler()
	var suite struct {
		Seed, Config string
		Cases        []struct {
			Method   string
			Body     map[string]string
			Status   int
			Response map[string]any
		}
	}
	data, err := os.ReadFile("testdata/dashboard_env.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &suite); err != nil {
		t.Fatal(err)
	}
	if len(suite.Cases) < 15 || len(modelpicker.EnvCatalog.Rows) < 330 {
		t.Fatal("incomplete dashboard env fixture")
	}
	dashboardSeed(t, filepath.Join(root, ".env"), suite.Seed)
	dashboardSeed(t, filepath.Join(root, "config.yaml"), suite.Config)
	for i, tc := range suite.Cases {
		target := "/api/env"
		if tc.Method == "POST" {
			target += "/reveal"
		}
		body, _ := json.Marshal(tc.Body)
		resp := dashboardSettingsCall(h, tc.Method, target, fixtureToken, string(body))
		if resp.Code != tc.Status {
			t.Fatalf("case %d %s: status %d, want %d", i, tc.Method, resp.Code, tc.Status)
		}
		var result map[string]any
		if err := json.Unmarshal(resp.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if tc.Method == "GET" {
			if bytes.Contains(resp.Body.Bytes(), []byte("TESTONLY-previous")) || bytes.Contains(resp.Body.Bytes(), []byte("TESTONLY-replacement")) {
				t.Fatal("value exposed in list")
			}
			result, _ = result[tc.Body["key"]].(map[string]any)
		}
		if !reflect.DeepEqual(result, tc.Response) {
			t.Errorf("case %d %s differs from official response", i, tc.Method)
		}
	}
	cfg, err := config.LoadUser(filepath.Join(root, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfgGet(cfg, "model", "api_key") != nil || cfgGet(cfg, "auxiliary", "helper", "api_key") != "TESTONLY-different" || cfgGet(cfg, "providers", "local", "api") != "https://host.invalid/v1" {
		t.Fatal("incorrect mirror cleanup")
	}
	if !oauth.StoreAt(root, "").IsSourceSuppressed("openai-api", "env:OPENAI_API_KEY") {
		t.Fatal("removed source was not suppressed")
	}
}

func TestDashboardEnvScopeAndAuthority(t *testing.T) {
	root := dashboardEnvHome(t)
	h := (&Server{token: fixtureToken}).Handler()
	other := seedFixtureProfile(t, "office")
	path := filepath.Join(other, ".env")
	t.Setenv("TESTONLY_CASE", "TESTONLY-process")
	dashboardSeed(t, path, "MULTI=\"line one\nTESTONLY_CASE=preserve\nline three\"\nTESTONLY_CASE=TESTONLY-old\n")
	for _, method := range []string{"GET", "PUT", "DELETE", "POST"} {
		target := "/api/env"
		if method == "POST" {
			target += "/reveal"
		}
		if dashboardSettingsCall(h, method, target, "", "{}").Code != 401 {
			t.Fatal("access without session")
		}
	}
	for _, key := range []string{"PATH", "LD_PRELOAD", "HERMES_HOME", "bad-key"} {
		resp := dashboardSettingsCall(h, "PUT", "/api/env", fixtureToken, `{"key":"`+key+`","value":"TESTONLY-bad"}`)
		if resp.Code != 400 {
			t.Fatalf("denylisted name: %d", resp.Code)
		}
	}
	body := `{"profile":"office","key":"TESTONLY_CASE","value":"TESTONLY-new"}`
	resp := dashboardSettingsCall(h, "PUT", "/api/env?profile=missing", fixtureToken, body)
	if resp.Code != 200 {
		t.Fatalf("write in profile: %d", resp.Code)
	}
	values := dotenv.ParseFile(path)
	if values["TESTONLY_CASE"] != "TESTONLY-new" || !strings.Contains(values["MULTI"], "TESTONLY_CASE=preserve") {
		t.Fatal("multiline binding was split")
	}
	if os.Getenv("TESTONLY_CASE") != "TESTONLY-process" {
		t.Fatal("process scope changed")
	}
	if _, err := os.Stat(filepath.Join(root, ".env")); !os.IsNotExist(err) {
		t.Fatal("parent env modified")
	}
	if dashboardSettingsCall(h, "POST", "/api/env/reveal", fixtureToken, `{"key":"TESTONLY_CASE"}`).Code != 404 {
		t.Fatal("looked up process env")
	}
	for i := 0; i < 5; i++ {
		code := dashboardSettingsCall(h, "POST", "/api/env/reveal", fixtureToken, body).Code
		if i < 4 && code != 200 || i == 4 && code != 429 {
			t.Fatalf("window %d: %d", i, code)
		}
	}
	var window dashboardRevealWindow
	now := time.Now()
	for i := 0; i < 5; i++ {
		if !window.accept(now) {
			t.Fatal("window too small")
		}
	}
	if window.accept(now.Add(time.Second*29)) || !window.accept(now.Add(time.Second*30)) {
		t.Fatal("window boundary")
	}
	if err := os.MkdirAll(filepath.Join(root, "managed"), 0700); err != nil {
		t.Fatal(err)
	}
	dashboardSeed(t, filepath.Join(root, "managed", ".env"), "TESTONLY_CASE=TESTONLY-managed\n")
	if dashboardSettingsCall(h, "DELETE", "/api/env", fixtureToken, body).Code != 400 {
		t.Fatal("ignored administrative lock")
	}
	if dotenv.ParseFile(path)["TESTONLY_CASE"] != "TESTONLY-new" {
		t.Fatal("locked value modified")
	}
}

func TestDashboardEnvRotation(t *testing.T) {
	root := dashboardEnvHome(t)
	h := (&Server{token: fixtureToken}).Handler()
	auth := filepath.Join(root, "auth.json")
	cache := filepath.Join(root, "provider_models_cache.json")
	dashboardSeed(t, auth, `{"credential_pool":{"openai-api":[{"id":"manual","source":"manual","access_token":"TESTONLY-manual"}]}}`)
	dashboardSeed(t, cache, `{"openai-api":{"models":["stale"]},"kept":{"models":["ok"]}}`)
	for _, value := range []string{"TESTONLY-first", "TESTONLY-second"} {
		body := `{"key":"OPENAI_API_KEY","value":"` + value + `"}`
		resp := dashboardSettingsCall(h, "PUT", "/api/env", fixtureToken, body)
		if resp.Code != 200 {
			t.Fatalf("rotate %d", resp.Code)
		}
		raw, err := os.ReadFile(auth)
		if err != nil || bytes.Contains(raw, []byte(value)) || !bytes.Contains(raw, []byte(oauth.FingerprintSecretValue(value))) || bytes.Count(raw, []byte("env:OPENAI_API_KEY")) != 1 {
			t.Fatal("borrowed pool metadata invalid")
		}
	}
	resp := dashboardSettingsCall(h, "DELETE", "/api/env", fixtureToken, `{"key":"OPENAI_API_KEY"}`)
	if resp.Code != 200 {
		t.Fatalf("delete: %d", resp.Code)
	}
	rows, err := oauth.StoreAt(root, "").ReadCredentialPoolFor("openai-api")
	if err != nil || len(rows) != 1 {
		t.Fatal("manual pool entry was lost")
	}
	raw, _ := os.ReadFile(cache)
	if bytes.Contains(raw, []byte("stale")) || !bytes.Contains(raw, []byte("kept")) {
		t.Fatal("cache scrubbed wrong owner")
	}
}
