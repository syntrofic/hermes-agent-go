package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDashboardBackendStatusMatchOfficial(t *testing.T) {
	root := p10bHome(t)
	t.Setenv("HERMES_HOME", filepath.Join(root, ".hermes"))
	t.Setenv("HOME", root)
	t.Setenv("HERMES_DATA_DIR_SUFFIX", "")
	root = filepath.Join(root, ".hermes")
	h := (&Server{token: fixtureToken}).Handler()
	target := "/api/gateway/migrate/backends/status"
	path := filepath.Join(root, "backend_migration.json")
	for _, dir := range []string{"logs", "backend_migration"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	dashboardSeed(t, filepath.Join(root, "logs", "backend-migration.log"), "test log\nhttps://user:TESTONLY@fixture.invalid\n")
	raw, err := os.ReadFile("testdata/dashboard_backend.json")
	if err != nil {
		t.Fatal(err)
	}
	var suite []struct {
		Name     string
		Entry    json.RawMessage
		Response map[string]any
	}
	if err := json.Unmarshal([]byte(strings.ReplaceAll(string(raw), "$HOME", root)), &suite); err != nil {
		t.Fatal(err)
	}
	if len(suite) != 8 {
		t.Fatal("incomplete backend fixture")
	}
	for _, tc := range suite {
		if string(tc.Entry) != "null" {
			dashboardSeed(t, path, string(tc.Entry))
		}
		if tc.Name == "refusal" {
			dashboardSeed(t, filepath.Join(root, "backend_migration", "detached-refused.json"), `{"at":101.0,"mode":"restore","exit_code":2,"reason":"fixture"}`)
		}
		resp := dashboardSettingsCall(h, "GET", target, fixtureToken, "")
		var got map[string]any
		if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &got) != nil || got["now"] == nil {
			t.Fatal("backend status response")
		}
		delete(got, "now")
		if !reflect.DeepEqual(got, tc.Response) {
			for k, v := range tc.Response {
				if !reflect.DeepEqual(got[k], v) {
					t.Errorf("case %s field %s differs", tc.Name, k)
				}
			}
			if len(got) != len(tc.Response) {
				t.Errorf("case %s response shape differs", tc.Name)
			}
		}
	}
	if dashboardSettingsCall(h, "GET", target, "", "").Code != 401 {
		t.Fatal("missing session accepted")
	}
	if dashboardSettingsCall(h, "GET", target+"?profile=unknown", fixtureToken, "").Code != 404 {
		t.Fatal("missing profile accepted")
	}
	dashboardSeed(t, filepath.Join(root, ".env"), "HERMES_DASHBOARD_SECRET=TESTONLY-session-key\n")
	dashboardSeed(t, filepath.Join(root, "logs", "backend-migration.log"), "TESTONLY-session-key "+fixtureToken+"\n")
	if resp := dashboardSettingsCall(h, "GET", target, fixtureToken, ""); strings.Contains(resp.Body.String(), "TESTONLY-") {
		t.Fatal("log exposed token")
	}
}
