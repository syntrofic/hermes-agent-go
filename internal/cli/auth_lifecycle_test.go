package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/oauth"
)

func isolateAuthTestEnvironment(t *testing.T) {
	t.Helper()
	for _, spec := range authCatalog.Providers {
		for _, key := range spec.Env {
			t.Setenv(key, "")
		}
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
}

func TestAuthLifecycleMatchOfficial(t *testing.T) {
	isolateAuthTestEnvironment(t)
	replayOracleHomeSuite(t, "auth_lifecycle.json")
}

func TestAuthRefreshPinnedTarget(t *testing.T) {
	isolateAuthTestEnvironment(t)
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("HERMES_HOME", h)
	body := `{"version":1,"providers":{},"credential_pool":{"openai-codex":[{"id":"entry1","source":"manual:device_code","auth_type":"oauth","priority":0,"label":"slot1","access_token":"TESTONLY_1","refresh_token":"TESTONLY_refresh","last_status":"exhausted","last_error_code":429},{"id":"entry2","source":"manual:device_code","auth_type":"oauth","priority":1,"label":"slot2","access_token":"TESTONLY_2"}]}}`
	if err := os.WriteFile(filepath.Join(h, "auth.json"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.FormValue("grant_type") != "refresh_token" || r.FormValue("refresh_token") != "TESTONLY_refresh" {
			t.Error("unexpected grant parameters")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"access_token":"TESTONLY_rotated","refresh_token":"TESTONLY_new","expires_in":3600}`))
	}))
	defer srv.Close()
	prev := authRefreshURL
	authRefreshURL = func(string) string { return srv.URL }
	t.Cleanup(func() { authRefreshURL = prev })
	rc, stdout, stderr := run("auth", "refresh", "openai-codex", "slot1")
	if rc != 0 || !strings.Contains(stdout, "status: ok") || strings.Contains(stdout+stderr, "TESTONLY") {
		t.Errorf("refresh failed or leaked a token")
	}
	pool, err := oauth.DefaultStore().ReadCredentialPool()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := authRows(pool, "openai-codex")
	if err != nil || len(rows) != 2 || rows[0].M["last_status"] != nil || rows[0].M["access_token"] != "TESTONLY_rotated" || rows[1].M["access_token"] != "TESTONLY_2" {
		t.Fatal("selected grant rotation did not preserve the sibling")
	}
}

func TestAuthEnvSourceNeverCopiesSecret(t *testing.T) {
	isolateAuthTestEnvironment(t)
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("HERMES_HOME", h)
	t.Setenv("DEEPSEEK_API_KEY", "TESTONLY_env_value")
	if rc, so, se := run("auth", "list", "deepseek"); rc != 0 || strings.Contains(so+se, "TESTONLY") {
		t.Fatal("credential metadata should not reveal key contents")
	}
	b, err := os.ReadFile(filepath.Join(h, "auth.json"))
	if err != nil || strings.Contains(string(b), "TESTONLY") || !strings.Contains(string(b), "secret_fingerprint") {
		t.Fatal("borrowed credential must persist as fingerprint only")
	}
}

func TestAuthOpenRouterLoginBoundToPool(t *testing.T) {
	isolateAuthTestEnvironment(t)
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", dir)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Error("expected token exchange")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"key":"TESTONLY_generated_openrouter"}`))
	}))
	defer srv.Close()
	prev := authOpenRouterKeysURL
	authOpenRouterKeysURL = srv.URL
	t.Cleanup(func() { authOpenRouterKeysURL = prev })
	rc, out, e := runWithStdin("TESTONLY_code\n", "auth", "add", "openrouter", "--type", "oauth", "--label", "slot")
	if rc != 0 || strings.Contains(out+e, "TESTONLY") {
		t.Fatalf("oauth add failed or disclosed token (rc=%d)", rc)
	}
	pool, err := oauth.DefaultStore().ReadCredentialPool()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := authRows(pool, "openrouter")
	if err != nil || len(rows) != 1 || rows[0].M["source"] != "manual:openrouter_pkce" || rows[0].M["access_token"] != "TESTONLY_generated_openrouter" {
		t.Fatal("missing pool row")
	}
	if state, err := oauth.DefaultStore().ProviderState("openrouter"); err != nil || state != nil {
		t.Fatal("oauth add should not shadow an existing singleton")
	}
}
