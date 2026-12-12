package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/config"
)

func dashboardSettingsCall(h http.Handler, method, target, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if token != "" {
		req.Header.Set(SessionHeaderName, token)
	}
	req.Header.Set("Content-Type", "application/json")
	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, req)
	return resp
}
func dashboardSeed(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestDashboardConfigMatchOfficial(t *testing.T) {
	dir := p10bHome(t)
	t.Setenv("TESTONLY_DASHBOARD_CONFIG", "TESTONLY-expanded")
	h := (&Server{token: fixtureToken}).Handler()
	raw, err := os.ReadFile("testdata/web_config.json")
	if err != nil {
		t.Fatal(err)
	}
	var suite struct {
		Seed  string
		Cases []struct {
			Name     string
			Status   int
			Body     json.RawMessage
			Disk     map[string]any
			Response map[string]any
		}
	}
	if err := json.Unmarshal(raw, &suite); err != nil {
		t.Fatal(err)
	}
	if len(suite.Cases) < 16 {
		t.Fatal("incomplete generated suite")
	}
	path := filepath.Join(dir, "config.yaml")
	for _, tc := range suite.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			dashboardSeed(t, path, suite.Seed)
			target := "/api/config"
			if strings.HasPrefix(tc.Name, "raw") {
				target += "/raw"
			}
			if tc.Name == "preserve" {
				target += "?preserve_language=true"
			}
			resp := dashboardSettingsCall(h, "PUT", target, fixtureToken, string(tc.Body))
			if resp.Code != tc.Status {
				t.Fatalf("status %d, want %d", resp.Code, tc.Status)
			}
			var result map[string]any
			if err := json.Unmarshal(resp.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if detail, ok := result["detail"].(string); ok {
				result["detail"], _, _ = strings.Cut(detail, ":")
			}
			if !reflect.DeepEqual(result, tc.Response) {
				t.Fatal("response differs from official")
			}
			cfg, err := config.LoadUser(path)
			if err != nil {
				t.Fatal(err)
			}
			data, err := compactJSON(cfg)
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.Disk) {
				for k, v := range tc.Disk {
					if !reflect.DeepEqual(got[k], v) {
						t.Errorf("persisted field %q differs from official", k)
					}
				}
				for k := range got {
					if _, ok := tc.Disk[k]; !ok {
						t.Errorf("unexpected field %q", k)
					}
				}
			}
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
				t.Fatal("config permissions")
			}
			if tc.Name == "partial" {
				b, _ := os.ReadFile(path)
				if !bytes.HasPrefix(b, []byte("# untouched heading")) {
					t.Fatal("comment lost")
				}
			}
		})
	}
}

func TestDashboardConfigProfiles(t *testing.T) {
	dir := p10bHome(t)
	h := (&Server{token: fixtureToken}).Handler()
	path := filepath.Join(seedFixtureProfile(t, "work"), "config.yaml")
	dashboardSeed(t, path, "\ufeff# header\r\nmodel: native\r\n")
	resp := dashboardSettingsCall(h, "GET", "/api/config/raw?profile=work", fixtureToken, "")
	var doc map[string]string
	if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &doc) != nil || doc["path"] != path || doc["yaml"] != "# header\nmodel: native\n" {
		t.Fatal("scoped raw read")
	}
	resp = dashboardSettingsCall(h, "PUT", "/api/config/raw?profile=unknown", fixtureToken, `{"profile":"work","yaml_text":"new: 2\n"}`)
	if resp.Code != 200 {
		t.Fatalf("raw profile save: %d", resp.Code)
	}
	resp = dashboardSettingsCall(h, "PUT", "/api/config?profile=work", fixtureToken, `{"config":{"feature":true}}`)
	if resp.Code != 200 {
		t.Fatalf("scoped save: %d", resp.Code)
	}
	cfg, err := config.LoadUser(path)
	if err != nil || cfg.M["new"] != int64(2) || cfg.M["feature"] != true || cfg.M["model"] != nil {
		t.Fatal("profile not updated")
	}
	if _, err := os.Stat(filepath.Join(dir, "config.yaml")); !os.IsNotExist(err) {
		t.Fatal("modified wrong profile")
	}
	resp = dashboardSettingsCall(h, "GET", "/api/config/raw", fixtureToken, "")
	if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &doc) != nil || doc["yaml"] != "" {
		t.Fatal("missing profile config")
	}
}

func TestDashboardConfigRejectsUnsafeWrites(t *testing.T) {
	dir := p10bHome(t)
	h := (&Server{token: fixtureToken}).Handler()
	path := filepath.Join(dir, "config.yaml")
	seed := "broken: [\n"
	dashboardSeed(t, path, seed)
	for i, tc := range []struct {
		target, token, body string
		code                int
	}{
		{"", "", `{"config":{}}`, 401},
		{"/raw", "", `{"yaml_text":"a: true"}`, 401},
		{"", fixtureToken, `{"config":[]}`, 422},
		{"", fixtureToken, `{"config":{}}{}`, 422},
		{"", fixtureToken, `{"config":{"foo":"TESTONLY-secret"}}`, 500},
		{"?preserve_language=nope", fixtureToken, `{"config":{}}`, 422},
		{"/raw", fixtureToken, `{"yaml_text":"a: &a [*a]"}`, 400},
		{"/raw", fixtureToken, `{"yaml_text":"a: 1\n---\nb: 2"}`, 400},
		{"/raw", fixtureToken, `{"yaml_text":"a: 1\na: 2"}`, 400},
		{"?profile=unknown", fixtureToken, `{"config":{}}`, 404},
		{"?profile=..", fixtureToken, `{"config":{}}`, 400},
	} {
		resp := dashboardSettingsCall(h, "PUT", "/api/config"+tc.target, tc.token, tc.body)
		if resp.Code != tc.code || strings.Contains(resp.Body.String(), "TESTONLY-secret") {
			t.Errorf("case %d: status %d, want %d", i, resp.Code, tc.code)
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != seed {
			t.Fatal("rejected input changed disk")
		}
	}
	link := filepath.Join(seedFixtureProfile(t, "linked"), "config.yaml")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "PUT"} {
		resp := dashboardSettingsCall(h, method, "/api/config/raw?profile=linked", fixtureToken, `{"yaml_text":"a: 2"}`)
		if resp.Code == http.StatusOK {
			t.Fatal("followed config symlink")
		}
	}
}

func TestDashboardConfigAutosave(t *testing.T) {
	dir := p10bHome(t)
	path := filepath.Join(dir, "config.yaml")
	h := (&Server{token: fixtureToken}).Handler()
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			body := fmt.Sprintf(`{"config":{"autosave":{"field%d":true}}}`, i)
			if resp := dashboardSettingsCall(h, "PUT", "/api/config", fixtureToken, body); resp.Code != 200 {
				t.Errorf("autosave: %d", resp.Code)
			}
		}(i)
	}
	wg.Wait()
	cfg, err := config.LoadUser(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		if cfgGet(cfg, "autosave", fmt.Sprintf("field%d", i)) != true {
			t.Fatal("concurrent write was lost")
		}
	}
}
