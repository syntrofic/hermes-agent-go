package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDashboardPoolMatchOfficial(t *testing.T) {
	root := dashboardEnvHome(t)
	h := (&Server{token: fixtureToken}).Handler()
	data, err := os.ReadFile("testdata/dashboard_pool.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Method   string
		Body     json.RawMessage
		Status   int
		Response map[string]any
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) != 15 {
		t.Fatal("incomplete pool fixture")
	}
	for i, tc := range cases {
		method, target := tc.Method, dashboardPoolPath
		if method == "ENV" {
			method, target = "PUT", "/api/env"
		}
		if method == "DELETE" {
			var args []any
			if err := json.Unmarshal(tc.Body, &args); err != nil {
				t.Fatal(err)
			}
			target += fmt.Sprintf("/%s/%.0f", args[0], args[1])
		}
		resp := dashboardSettingsCall(h, method, target, fixtureToken, string(tc.Body))
		if resp.Code != tc.Status {
			t.Errorf("case %d %s status %d want %d", i, method, resp.Code, tc.Status)
		}
		if bytes.Contains(resp.Body.Bytes(), []byte("TESTONLY-")) {
			t.Fatal("exposed raw value")
		}
		var got map[string]any
		if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if owners, ok := got["providers"].([]any); ok {
			for _, p := range owners {
				for _, item := range p.(map[string]any)["entries"].([]any) {
					row := item.(map[string]any)
					if row["id"] == "" {
						t.Fatal("empty credential ID")
					}
					row["id"] = "<id>"
				}
			}
		}
		if !reflect.DeepEqual(got, tc.Response) {
			t.Errorf("case %d %s response differs", i, method)
		}
	}
	if info, err := os.Stat(filepath.Join(root, "auth.json")); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("private auth file")
	}
}

func TestDashboardPoolRefusesAmbiguousRemoval(t *testing.T) {
	root := dashboardEnvHome(t)
	h := (&Server{token: fixtureToken}).Handler()
	profile := seedFixtureProfile(t, "lab")
	dashboardSeed(t, filepath.Join(profile, "config.yaml"), "{}\n")
	secret := "TESTONLY-synthetic"
	body := `{"provider":"example","api_key":"` + secret + `","label":"` + secret + `"}`
	if dashboardSettingsCall(h, "POST", dashboardPoolPath, "", body).Code != 401 {
		t.Fatal("anonymous add")
	}
	if dashboardSettingsCall(h, "POST", dashboardPoolPath+"?profile=lab", fixtureToken, body).Code != 200 {
		t.Fatal("scoped add")
	}
	resp := dashboardSettingsCall(h, "GET", dashboardPoolPath+"?profile=lab", fixtureToken, "")
	if resp.Code != 200 || bytes.Contains(resp.Body.Bytes(), []byte(secret)) {
		t.Fatal("label leaked credential")
	}
	if dashboardSettingsCall(h, "DELETE", dashboardPoolPath+"/example/1", fixtureToken, "").Code != 400 {
		t.Fatal("ambiguous deletion accepted")
	}
	if dashboardSettingsCall(h, "DELETE", dashboardPoolPath+"/example/1?profile=lab", fixtureToken, "").Code != 200 {
		t.Fatal("scoped delete rejected")
	}
	if _, err := os.Stat(filepath.Join(root, "auth.json")); !os.IsNotExist(err) {
		t.Fatal("modified wrong profile")
	}
}
