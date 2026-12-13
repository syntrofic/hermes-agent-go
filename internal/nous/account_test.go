package nous

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadAccountForProfileUsesScopedTokenAndEntitlement(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "profiles", "office")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(profile, "auth.json")
	var authorization string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/oauth/account" {
			http.NotFound(w, r)
			return
		}
		authorization = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"paid_service_access":{"allowed":false},"tool_access":{"enabled":true,"coverage":{"fal":true,"fal-video":false}}}`))
	}))
	defer srv.Close()
	auth, err := json.Marshal(map[string]any{
		"version": 1,
		"providers": map[string]any{
			"nous": map[string]any{"access_token": "TESTONLY-office-token", "portal_base_url": srv.URL},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, auth, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := LoadAccountForProfile(context.Background(), AccountOptions{Home: profile, Root: root, Env: map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
	if authorization != "Bearer TESTONLY-office-token" || !info.LoggedIn || !info.Entitled() {
		t.Fatalf("account lookup: auth=%q info=%+v", authorization, info)
	}
	if !info.EntitledFor("fal") || info.EntitledFor("fal-video") {
		t.Fatalf("free-pool coverage was not narrowed: %+v", info)
	}
}

func TestLoadAccountForProfileFailsClosedWithoutToken(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "profiles", "empty")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	info, err := LoadAccountForProfile(context.Background(), AccountOptions{Home: profile, Root: root, Env: map[string]string{}})
	if err != nil || info == nil || info.LoggedIn || info.Entitled() {
		t.Fatalf("missing token must fail closed: info=%+v err=%v", info, err)
	}
}
