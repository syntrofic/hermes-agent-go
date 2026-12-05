package plugins_test

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestOAuthNoticeAndSettingsFromFixture(t *testing.T) {
	man := map[string]any{
		"name": "TESTONLY-oauth",
		"oauth": []any{map[string]any{
			"id": "svc",
			"authorize_url": "https://login.example.test/authorize",
			"token_url":     "https://login.example.test/token",
			"scopes":        []any{"read"},
			"client_id_env": "TESTONLY_CLIENT_ID",
			"hosts":         []any{"api.example.test"},
		}},
	}
	notice := plugins.OAuthNotice(man)
	if !strings.Contains(notice, "hermes auth add TESTONLY-oauth:svc") {
		t.Fatalf("%q", notice)
	}
	fields := plugins.BuildSettingsFields("TESTONLY/plug", map[string]any{
		"token": map[string]any{"type": "secret"},
	}, nil, nil)
	if len(fields) != 1 || fields[0]["has_value"] != false {
		t.Fatalf("%v", fields)
	}
	if plugins.DisplayValue(fields[0]) != "not set" {
		t.Fatal("not set")
	}
}
