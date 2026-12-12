package server

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
)

func TestDashboardEndpointsMatchOfficial(t *testing.T) {
	root := dashboardEnvHome(t)
	h := (&Server{token: fixtureToken}).Handler()
	var suite struct {
		Seed  string
		Cases []struct {
			Method, Suffix string
			Body           json.RawMessage
			Status         int
			Response       map[string]any
			Model          map[string]any
			Env            []string
		}
	}
	data, err := os.ReadFile("testdata/dashboard_endpoints.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &suite); err != nil {
		t.Fatal(err)
	}
	if len(suite.Cases) < 20 {
		t.Fatal("incomplete provider suite")
	}
	path := filepath.Join(root, "config.yaml")
	dashboardSeed(t, path, suite.Seed)
	for i, tc := range suite.Cases {
		resp := dashboardSettingsCall(h, tc.Method, customEndpointPath+tc.Suffix, fixtureToken, string(tc.Body))
		if resp.Code != tc.Status {
			t.Errorf("case %d %s: status %d, want %d", i, tc.Method, resp.Code, tc.Status)
		}
		var result map[string]any
		if err := json.Unmarshal(resp.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(result, tc.Response) {
			for k, v := range tc.Response {
				if !reflect.DeepEqual(result[k], v) {
					t.Errorf("case %d %s response field %s differs", i, tc.Method, k)
				}
			}
			if len(tc.Response) != len(result) {
				t.Errorf("case %d %s response shape differs", i, tc.Method)
			}
		}
		cfg, err := config.LoadUser(path)
		if err != nil {
			t.Fatalf("case %d config unreadable", i)
		}
		b, err := compactJSON(cfg.M["model"])
		var got map[string]any
		if err != nil || json.Unmarshal(b, &got) != nil || !reflect.DeepEqual(got, tc.Model) {
			t.Errorf("case %d model mirror differs", i)
		}
		var env []string
		for k := range dotenv.ParseFile(filepath.Join(root, ".env")) {
			env = append(env, k)
		}
		slices.Sort(env)
		if !slices.Equal(env, tc.Env) {
			t.Errorf("case %d credential names differ", i)
		}
		disk, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(disk, []byte("TESTONLY-panel-key")) || bytes.Contains(resp.Body.Bytes(), []byte("TESTONLY-panel-key")) || bytes.Contains(resp.Body.Bytes(), []byte("TESTONLY-old-key")) {
			t.Fatal("credential leaked")
		}
	}
}

func TestDashboardEndpointScope(t *testing.T) {
	root := dashboardEnvHome(t)
	other := seedFixtureProfile(t, "studio")
	dashboardSeed(t, filepath.Join(other, "config.yaml"), "enabled: true\n")
	h := (&Server{token: fixtureToken}).Handler()
	target := customEndpointPath + "?profile=studio"
	body := `{"name":"studio","model":"unit","base_url":"http://localhost:8123/v1","api_key":"TESTONLY-key-studio","make_default":true,"model_details":[{"id":"unit","canonical_model":"base","reasoning_effort":"high"}]}`
	if dashboardSettingsCall(h, "POST", target, "", body).Code != 401 {
		t.Fatal("anonymous endpoint write")
	}
	if dashboardSettingsCall(h, "POST", target, fixtureToken, body).Code != 200 {
		t.Fatal("profile write")
	}
	cfg, err := config.LoadUser(filepath.Join(other, "config.yaml"))
	if err != nil || cfgGet(cfg, "model", "default") != "base" || cfgGet(cfg, "agent", "reasoning_overrides", "base") != "high" || cfgGet(cfg, "model", "api_key") != nil {
		t.Fatal("model alias save")
	}
	key, _ := cfgGet(cfg, "model", "key_env").(string)
	if !strings.HasPrefix(key, "HERMES_PROVIDER_STUDIO_") || dotenv.ParseFile(filepath.Join(other, ".env"))[key] != "TESTONLY-key-studio" {
		t.Fatal("missing scoped secret")
	}
	for _, name := range []string{".env", "config.yaml"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatal("parent profile touched")
		}
	}
	if config.ConfigPathAPIKeyEnv([]string{"providers", "my-host", "api_key"}) == config.ConfigPathAPIKeyEnv([]string{"providers", "my.host", "api_key"}) {
		t.Fatal("endpoint slug collision")
	}
	before, _ := os.ReadFile(filepath.Join(other, "config.yaml"))
	for _, bad := range []string{`{}`, `{"base_url":"x"}`, strings.Replace(body, "TESTONLY-key-studio", "***", 1), strings.Replace(body, "http://localhost:8123", "file:///etc", 1)} {
		if code := dashboardSettingsCall(h, "POST", target, fixtureToken, bad).Code; code < 400 || code >= 500 {
			t.Fatalf("bad form %d", code)
		}
	}
	after, _ := os.ReadFile(filepath.Join(other, "config.yaml"))
	if !bytes.Equal(before, after) {
		t.Fatal("invalid edit reached disk")
	}
}

func TestDashboardEndpointKeepsManualPoolBound(t *testing.T) {
	root := dashboardEnvHome(t)
	path := filepath.Join(root, "config.yaml")
	seed := "providers:\n  office:\n    name: Office\n    base_url: https://previous.invalid/v1\n    model: unit\n"
	dashboardSeed(t, path, seed)
	dashboardSeed(t, filepath.Join(root, "auth.json"), `{"credential_pool":{"custom:office":[{"id":"fixture","source":"manual","access_token":"TESTONLY-manual"}]}}`)
	h := (&Server{token: fixtureToken}).Handler()
	for _, key := range []string{"", `,"api_key":"TESTONLY-new"`} {
		body := `{"name":"Office","base_url":"https://else.invalid/v1","model":"unit"` + key + "}"
		resp := dashboardSettingsCall(h, "POST", customEndpointPath, fixtureToken, body)
		if resp.Code != 400 {
			t.Fatalf("manual pool rebind accepted: %d", resp.Code)
		}
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != seed {
		t.Fatal("blocked edit changed config")
	}
	if _, err := os.Stat(filepath.Join(root, ".env")); !os.IsNotExist(err) {
		t.Fatal("blocked edit changed .env")
	}
}
