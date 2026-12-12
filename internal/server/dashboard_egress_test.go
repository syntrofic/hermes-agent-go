package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/egress"
)

func TestDashboardEgressMatchOfficial(t *testing.T) {
	root := p10bHome(t)
	t.Setenv("PATH", filepath.Join(root, "no-programs"))
	for _, key := range egress.NonBearerProviders {
		t.Setenv(key, "")
	}
	other := seedFixtureProfile(t, "alt")
	dashboardSeed(t, filepath.Join(other, "config.yaml"), "proxy: {enabled: true}\n")
	proxy := filepath.Join(other, "proxy")
	if err := os.Mkdir(proxy, 0700); err != nil {
		t.Fatal(err)
	}
	dashboardSeed(t, filepath.Join(proxy, "mappings.json"), `{"tokens":[{"env_name":"TESTONLY_VAR","proxy_token":"TESTONLY-mapped-secret","upstream_hosts":["unit.invalid"]}]}`)
	h := (&Server{token: fixtureToken}).Handler()
	data, err := os.ReadFile("testdata/dashboard_egress.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []map[string]string
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	for i, query := range []string{"", "?profile=alt"} {
		resp := dashboardSettingsCall(h, "GET", "/api/egress/status"+query, fixtureToken, "")
		var got map[string]string
		if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &got) != nil || got["text"] != fixtures[i]["text"] {
			t.Fatalf("case %d egress differs from official", i)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "proxy")); !os.IsNotExist(err) {
		t.Fatal("status created proxy directory")
	}
	if dashboardSettingsCall(h, "GET", "/api/egress/status", "", "").Code != 401 {
		t.Fatal("missing auth accepted")
	}
}
