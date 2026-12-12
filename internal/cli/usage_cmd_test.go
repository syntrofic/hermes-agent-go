package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/oauth"
)

func usageHome(t *testing.T) string {
	h := oneshotHome(t)
	isolateAuthTestEnvironment(t)
	for _, name := range []string{"HERMES_CODEX_BASE_URL", "HERMES_INFERENCE_PROVIDER", "CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_TOKEN", "ANTHROPIC_API_KEY"} {
		t.Setenv(name, "")
	}
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(h, "mock-claude"))
	return h
}
func TestUsageFailuresAndUnavailable(t *testing.T) {
	usageHome(t)
	for name, reason := range map[string]string{"unregistered": "the provider has no usage endpoint", "openai-codex": "no credential is configured for it", "anthropic": "no credential is configured for it"} {
		code, out, se := run("usage", "--provider", name, "--json")
		if code != 1 || out != "" || se != "No account usage available for provider '"+name+"': "+reason+".\n" {
			t.Fatalf("%s: %d %q %q", name, code, out, se)
		}
	}
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-api-TESTONLY")
	code, out, se := run("usage", "--provider", "anthropic")
	if code != 0 || se != "" || strings.Contains(out, "TESTONLY") || !strings.Contains(out, "OAuth-backed Claude") {
		t.Fatalf("anthropic %d %q %q", code, out, se)
	}
}

func TestUsageCodexRefreshSelection(t *testing.T) {
	h := usageHome(t)
	if e := os.WriteFile(filepath.Join(h, "config.yaml"), []byte("model:\n  provider: openai-codex\n  default: sample\n"), 0600); e != nil {
		t.Fatal(e)
	}
	body := `{"version":1,"providers":{},"credential_pool":{"openai-codex":[{"id":"one","auth_type":"oauth","priority":0,"access_token":"TESTONLY_a","refresh_token":"TESTONLY_refresh"},{"id":"two","auth_type":"oauth","priority":1,"access_token":"TESTONLY_b","refresh_token":"TESTONLY_other"}]}}`
	if e := os.WriteFile(filepath.Join(h, "auth.json"), []byte(body), 0600); e != nil {
		t.Fatal(e)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rotate":
			if r.Method != "POST" || r.FormValue("refresh_token") != "TESTONLY_refresh" {
				t.Error("wrong grant")
				w.WriteHeader(403)
				return
			}
			w.Write([]byte(`{"access_token":"TESTONLY_new","refresh_token":"TESTONLY_rotated","expires_in":3600}`))
		case "/backend-api/wham/usage":
			switch r.Header.Get("Authorization") {
			case "Bearer TESTONLY_a":
				w.WriteHeader(401)
			case "Bearer TESTONLY_new":
				w.Write([]byte(`{"rate_limit":{"primary_window":{"used_percent":15,"limit_window_seconds":604800}}}`))
			default:
				t.Error("wrong account")
				w.WriteHeader(403)
			}
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	prev := authRefreshURL
	authRefreshURL = func(string) string { return srv.URL + "/rotate" }
	t.Cleanup(func() { authRefreshURL = prev })
	t.Setenv("HERMES_CODEX_BASE_URL", srv.URL+"/backend-api/codex")
	code, out, se := run("usage", "--json")
	if code != 0 || se != "" || !json.Valid([]byte(out)) || !strings.Contains(out, "Weekly") || strings.Contains(out, "TESTONLY") {
		t.Fatalf("usage %d %q %q", code, out, se)
	}
	pool, e := oauth.DefaultStore().ReadCredentialPool()
	if e != nil {
		t.Fatal(e)
	}
	rows, e := authRows(pool, "openai-codex")
	if e != nil || len(rows) != 2 || rows[0].M["access_token"] != "TESTONLY_new" || rows[1].M["access_token"] != "TESTONLY_b" {
		t.Fatal("incorrect credential rotation")
	}
}

func TestUsageOpenRouterCredits(t *testing.T) {
	usageHome(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-or-TESTONLY_KEY" {
			t.Error("wrong bearer")
		}
		if r.URL.Path == "/credits" {
			w.Write([]byte(`{"data":{"total_credits":20,"total_usage":3}}`))
			return
		}
		w.WriteHeader(404)
	}))
	defer srv.Close()
	t.Setenv("OPENROUTER_BASE_URL", srv.URL)
	t.Setenv("OPENROUTER_API_KEY", "sk-or-TESTONLY_KEY")
	code, out, se := run("usage", "--provider", "openrouter")
	if code != 0 || se != "" || !strings.Contains(out, "Credits balance: $17.00") || strings.Contains(out, "TESTONLY") {
		t.Fatalf("usage %d %q %q", code, out, se)
	}
}
