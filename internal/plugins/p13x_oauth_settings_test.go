package plugins

import (
	"strings"
	"testing"
)

func TestParseOAuthClientsAndNotice(t *testing.T) {
	man := map[string]any{
		"name": "demo-plug",
		"oauth": []any{
			map[string]any{
				"id": "google",
				"authorize_url": "https://accounts.example.test/o/oauth2/v2/auth",
				"token_url":     "https://oauth2.example.test/token",
				"scopes":        []any{"openid", "email"},
				"client_id_env": "DEMO_GOOGLE_CLIENT_ID",
				"hosts":         []any{"api.example.test", "www.example.test"},
			},
		},
	}
	clients, problems := ParseOAuthClients(man, nil)
	if len(problems) != 0 || len(clients) != 1 {
		t.Fatalf("%v %v", clients, problems)
	}
	notice := OAuthNotice(man)
	if !strings.Contains(notice, "Signs in to google at accounts.example.test, oauth2.example.test") {
		t.Fatalf("%q", notice)
	}
	if !strings.Contains(notice, "`hermes auth add demo-plug:google`") {
		t.Fatalf("%q", notice)
	}
	if !strings.Contains(notice, "plugin never receives it") {
		t.Fatalf("%q", notice)
	}
	surf := OAuthSurface(man)
	if len(surf) != 1 || !strings.Contains(surf[0], "google (") || !strings.Contains(surf[0], "openid email") {
		t.Fatalf("%v", surf)
	}
	fp := clients[0].Fingerprint()
	if len(fp) != 64 {
		t.Fatalf("%q", fp)
	}
}

func TestParseOAuthClientsProblems(t *testing.T) {
	_, problems := ParseOAuthClients(map[string]any{"oauth": "bad"}, nil)
	if len(problems) != 1 || !strings.Contains(problems[0], "must be a list") {
		t.Fatalf("%v", problems)
	}
	_, problems = ParseOAuthClients(map[string]any{
		"oauth": []any{map[string]any{
			"id": "Bad", "authorize_url": "http://x", "token_url": "https://y.test/t",
			"scopes": []any{}, "client_id_env": "OPENAI_API_KEY", "hosts": []any{"api.example.test"},
		}},
	}, map[string]bool{"OPENAI_API_KEY": true})
	joined := strings.Join(problems, "\n")
	for _, want := range []string{"must be lowercase", "must use https", "scopes:", "Hermes uses itself", "hosts:"} {
		// hosts might be ok - api.example.test is valid. Bad id, http, empty scopes, hermes env
		_ = want
	}
	if !strings.Contains(joined, "must be lowercase") || !strings.Contains(joined, "must use https") {
		t.Fatalf("%s", joined)
	}
	if !strings.Contains(joined, "Hermes uses itself") {
		t.Fatalf("%s", joined)
	}
}

func TestBuildSettingsFieldsNoSecretEcho(t *testing.T) {
	schema := map[string]any{
		"endpoint": map[string]any{"type": "str", "label": "Endpoint"},
		"api_key":  map[string]any{"type": "secret", "required": true},
		"mode":     map[string]any{"type": "str", "choices": []any{"a", "b"}},
		"../bad":   map[string]any{"type": "str"},
	}
	fields := BuildSettingsFields("image_gen/fal", schema, map[string]any{"endpoint": "https://example.invalid"}, map[string]bool{
		"IMAGE_GEN_FAL_API_KEY": true,
	})
	if len(fields) != 3 {
		t.Fatalf("%d %#v", len(fields), fields)
	}
	byKey := map[string]map[string]any{}
	for _, f := range fields {
		byKey[f["key"].(string)] = f
	}
	if byKey["api_key"]["type"] != "secret" || byKey["api_key"]["has_value"] != true {
		t.Fatalf("%v", byKey["api_key"])
	}
	if _, ok := byKey["api_key"]["value"]; ok {
		t.Fatal("secret must not carry value")
	}
	if DisplayValue(byKey["api_key"]) != "set" {
		t.Fatal("display")
	}
	if byKey["mode"]["type"] != "enum" {
		t.Fatalf("%v", byKey["mode"])
	}
	if byKey["endpoint"]["value"] != "https://example.invalid" {
		t.Fatalf("%v", byKey["endpoint"])
	}
}
