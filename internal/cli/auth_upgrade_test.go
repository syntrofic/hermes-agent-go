package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
)

func TestAuthUpgradeMatchOfficial(t *testing.T) {
	isolateAuthTestEnvironment(t)
	t.Setenv("HERMES_SHARED_AUTH_DIR", t.TempDir())
	replayOracleHomeSuite(t, "auth_upgrade.json")
}

func TestAuthUpgradeClaimsGuestOnce(t *testing.T) {
	isolateAuthTestEnvironment(t)
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("HERMES_SHARED_AUTH_DIR", filepath.Join(dir, "shared"))
	var claims atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/oauth/device/code":
			fmt.Fprint(w, `{"device_code":"TESTONLY_device","user_code":"0000","verification_uri":"http://127.0.0.1:1","verification_uri_complete":"http://127.0.0.1:1/?code=0000","expires_in":30,"interval":1}`)
		case "/api/oauth/token":
			if r.FormValue("device_code") != "TESTONLY_device" {
				t.Error("wrong device code")
			}
			fmt.Fprint(w, `{"access_token":"TESTONLY_account","refresh_token":"TESTONLY_refresh","expires_in":3600}`)
		case "/api/anonymous/claim":
			claims.Add(1)
			var body struct{ Token string }
			if r.Header.Get("Authorization") != "Bearer TESTONLY_account" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Token != "TESTONLY_guest" {
				t.Error("wrong handoff")
			}
			fmt.Fprint(w, `{"status":"claimed","connectors":{"kind":"none"}}`)
		default:
			t.Error("unknown device flow request")
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	previous := authNousPortal
	authNousPortal = srv.URL
	t.Cleanup(func() { authNousPortal = previous })
	f := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(f, []byte(`{"version":1,"providers":{"nous":{"auth_method":"anonymous","anon_token":"TESTONLY_guest"}},"credential_pool":{"nous":[{"auth_method":"anonymous","source":"device_code","id":"guest","access_token":"TESTONLY_old","priority":0}]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("model:\n  provider: nous\n  default: nous/welcome\n  base_url: https://welcome-api.nousresearch.com/v1\nextra: keep\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"There were no free-tier apps to move.", "Already signed in."} {
		rc, out, e := run("auth", "upgrade", "--no-browser")
		if rc != 0 || strings.Contains(out+e, "TESTONLY") || !strings.Contains(out, want) {
			t.Fatalf("upgrade failed, missed expected message or disclosed a secret (rc=%d)", rc)
		}
	}
	if claims.Load() != 1 {
		t.Fatalf("claims=%d", claims.Load())
	}
	data, err := os.ReadFile(filepath.Join(dir, "shared", "guest_handoff.json"))
	if err != nil || !strings.Contains(string(data), `"claimed"`) || strings.Contains(string(data), "TESTONLY") {
		t.Fatal("retired guest data not purged")
	}
	pool, err := oauth.DefaultStore().ReadCredentialPool()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := authRows(pool, "nous")
	if err != nil || len(rows) != 1 || authString(rows[0], "auth_method") == "anonymous" {
		t.Fatal("singleton was not replaced")
	}
	cfg, err := config.LoadUser(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	model, _ := config.GetNested(cfg, []string{"model", "default"})
	base, _ := config.GetNested(cfg, []string{"model", "base_url"})
	if cfg.M["extra"] != "keep" || model == "nous/welcome" || base != oauth.DefaultNousInferenceURL {
		t.Fatal("failed to move away from guest route")
	}
}

func TestAuthUpgradeFailureRetainsGuest(t *testing.T) {
	isolateAuthTestEnvironment(t)
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("HERMES_SHARED_AUTH_DIR", filepath.Join(dir, "shared"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "TESTONLY_secret", 403) }))
	defer srv.Close()
	previous := authNousPortal
	authNousPortal = srv.URL
	t.Cleanup(func() { authNousPortal = previous })
	f := filepath.Join(dir, "auth.json")
	before := `{"version":1,"providers":{"nous":{"auth_method":"anonymous","anon_token":"TESTONLY_previous"}}}`
	if err := os.WriteFile(f, []byte(before), 0600); err != nil {
		t.Fatal(err)
	}
	rc, out, e := run("auth", "upgrade", "--no-browser")
	if rc == 0 || strings.Contains(out+e, "TESTONLY") {
		t.Fatal("failed grant should not be accepted or printed")
	}
	after, err := os.ReadFile(f)
	if err != nil || string(after) != before {
		t.Fatal("failed grant changed guest credentials")
	}
}
