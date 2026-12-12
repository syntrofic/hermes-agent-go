package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/modelpicker"
)

func modelFixture(t *testing.T) string {
	root := dashboardEnvHome(t)
	for k := range modelpicker.EnvCatalog.Providers {
		t.Setenv(k, "")
	}
	for _, k := range []string{"OPENROUTER_API_KEY", "OPENAI_API_KEY", "ANTHROPIC_API_KEY"} {
		t.Setenv(k, "")
	}
	return root
}

func TestDashboardModelReadOfficial(t *testing.T) {
	var rows []struct {
		Config                                  json.RawMessage
		Env                                     map[string]string
		Info, Options, Explicit, Moa, Auxiliary map[string]any
	}
	raw, err := os.ReadFile("../modelpicker/testdata/model_picker.json")
	if err != nil || json.Unmarshal(raw, &rows) != nil || len(rows) != 7 {
		t.Fatal("bad model fixture")
	}
	for idx, row := range rows {
		root := modelFixture(t)
		h := (&Server{token: fixtureToken}).Handler()
		env := ""
		for k, v := range row.Env {
			env += k + "=" + v + "\n"
		}
		dashboardSeed(t, filepath.Join(root, "config.yaml"), string(row.Config))
		dashboardSeed(t, filepath.Join(root, ".env"), env)
		for key, want := range map[string]map[string]any{"info": row.Info, "options": row.Options, "options?explicit_only=true": row.Explicit, "moa": row.Moa, "auxiliary": row.Auxiliary} {
			path := "/api/model/" + key
			if dashboardSettingsCall(h, "GET", path, "", "").Code != 401 {
				t.Fatal("anonymous model read")
			}
			r := dashboardSettingsCall(h, "GET", path, fixtureToken, "")
			var got map[string]any
			if r.Code != 200 || strings.Contains(r.Body.String(), "TESTONLY") || json.Unmarshal(r.Body.Bytes(), &got) != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("profile %d %s mismatch", idx, key)
			}
		}
	}
}

func TestDashboardModelUpdatesOfficial(t *testing.T) {
	var rows []struct {
		Suffix string
		Body   json.RawMessage
		Status int
		Reply  map[string]any
	}
	raw, err := os.ReadFile("testdata/dashboard_models.json")
	if err != nil || json.Unmarshal(raw, &rows) != nil || len(rows) != 20 {
		t.Fatal("bad model assignment fixture")
	}
	root := modelFixture(t)
	h := (&Server{token: fixtureToken}).Handler()
	other := seedFixtureProfile(t, "studio")
	cfgPath := filepath.Join(other, "config.yaml")
	dashboardSeed(t, cfgPath, "# keep this comment\nextra: unchanged\n")
	for idx, row := range rows {
		path := "/api/model/" + row.Suffix + "?profile=studio"
		method := "POST"
		if row.Suffix == "moa" {
			method = "PUT"
		}
		if dashboardSettingsCall(h, method, path, "", string(row.Body)).Code != 401 {
			t.Fatal("anonymous model change")
		}
		prev, _ := os.ReadFile(cfgPath)
		r := dashboardSettingsCall(h, method, path, fixtureToken, string(row.Body))
		var got map[string]any
		if r.Code != row.Status || strings.Contains(r.Body.String(), "TESTONLY") || json.Unmarshal(r.Body.Bytes(), &got) != nil || !reflect.DeepEqual(got, row.Reply) {
			t.Errorf("case %d %s mismatch got HTTP %d (want %d)", idx, row.Suffix, r.Code, row.Status)
		}
		data, _ := os.ReadFile(cfgPath)
		if strings.Contains(string(data), "TESTONLY") || !strings.Contains(string(data), "unchanged") {
			t.Fatalf("case %d key disclosure or data loss", idx)
		}
		if row.Status >= 400 && string(prev) != string(data) {
			t.Errorf("refused save changed config %d", idx)
		}
		cfg, err := config.LoadUser(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		env := dotenv.ParseFile(filepath.Join(other, ".env"))
		switch idx {
		case 8:
			if env["AUXILIARY_VISION_API_KEY"] != "TESTONLY-aux-key" || cfgGet(cfg, "auxiliary", "vision", "api_key") != "${AUXILIARY_VISION_API_KEY}" {
				t.Error("auxiliary key placement")
			}
		case 9:
			if cfgGet(cfg, "auxiliary", "vision", "api_key") != nil || cfgGet(cfg, "auxiliary", "vision", "base_url") != nil {
				t.Error("stale credentials")
			}
		case 12:
			key := modelAddressKey("http://127.0.0.1:12222/v1")
			if env[key] != "TESTONLY-main-key" || cfgGet(cfg, "model", "api_key") != "${"+key+"}" {
				t.Error("main key placement")
			}
		case 14:
			if cfgGet(cfg, "model", "api_key") != nil {
				t.Error("main key retained across endpoint change")
			}
		case 19:
			if cfgGet(cfg, "moa", "presets", "full") != nil {
				t.Error("deleted preset resurrected")
			}
		}
	}
	if _, err := os.Stat(filepath.Join(root, "config.yaml")); !os.IsNotExist(err) {
		t.Fatal("wrong profile write")
	}
}

func TestDashboardModelProfileAndGuards(t *testing.T) {
	root := modelFixture(t)
	other := seedFixtureProfile(t, "studio")
	path := filepath.Join(other, "config.yaml")
	dashboardSeed(t, path, "model:\n  provider: custom\n  base_url: https://old.invalid/v1\n  api_key: TESTONLY-old-key\n  context_length: 4444\n")
	dashboardSeed(t, filepath.Join(other, ".env"), "OPENAI_API_KEY=TESTONLY-studio-key-value\n")
	h := (&Server{token: fixtureToken}).Handler()
	read := dashboardSettingsCall(h, "GET", "/api/model/recommended-default?profile=studio&provider=OPENAI-API", fixtureToken, "")
	if read.Code != 200 || !strings.Contains(read.Body.String(), "gpt-6.2-sol") {
		t.Fatal("missing pinned recommendation")
	}
	form := `{"provider":"openai-api","model":"gpt-4o"}`
	r := dashboardSettingsCall(h, "PUT", "/api/profiles/studio/model", fixtureToken, form)
	if r.Code != 200 {
		t.Fatalf("profile update %d", r.Code)
	}
	cfg, err := config.LoadUser(path)
	if err != nil || cfgGet(cfg, "model", "default") != "gpt-4o" || cfgGet(cfg, "model", "api_key") != nil || cfgGet(cfg, "model", "context_length") != nil {
		t.Fatal("old pin or secret inherited")
	}
	prev, _ := os.ReadFile(path)
	for _, model := range []string{"openai/gpt-5.5-pro", "meta-contributor"} {
		r := dashboardSettingsCall(h, "POST", "/api/model/set?profile=studio", fixtureToken, `{"provider":"openrouter","model":"`+model+`","scope":"main"}`)
		if r.Code != 200 || !strings.Contains(r.Body.String(), `"confirm_required":true`) {
			t.Fatal("confirmation missing")
		}
	}
	if next, _ := os.ReadFile(path); string(next) != string(prev) {
		t.Fatal("wrote before confirmation")
	}
	if _, err := os.Stat(filepath.Join(root, "config.yaml")); !os.IsNotExist(err) {
		t.Fatal("wrote default profile")
	}
	lock := filepath.Join(root, "managed")
	if os.MkdirAll(lock, 0700) != nil {
		t.Fatal("seed")
	}
	t.Setenv("HERMES_MANAGED_DIR", lock)
	dashboardSeed(t, filepath.Join(lock, ".env"), "AUXILIARY_APPROVAL_API_KEY=TESTONLY-admin\n")
	refused := dashboardSettingsCall(h, "POST", "/api/model/set?profile=studio", fixtureToken, `{"scope":"auxiliary","provider":"custom","model":"fixture","api_key":"TESTONLY-private","base_url":"https://unit.invalid"}`)
	if refused.Code != 400 {
		t.Fatal("managed slot write")
	}
	if b, _ := os.ReadFile(filepath.Join(other, ".env")); strings.Contains(string(b), "TESTONLY-private") {
		t.Fatal("partial multi-slot write")
	}
}
