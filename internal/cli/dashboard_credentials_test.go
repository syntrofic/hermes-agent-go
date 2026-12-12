package cli

import (
	"bytes"
	"encoding/base64"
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
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"golang.org/x/crypto/scrypt"
)

func credentialHome(t *testing.T) string {
	isolateAuthTestEnvironment(t)
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("HERMES_SHARED_AUTH_DIR", filepath.Join(dir, "shared"))
	t.Setenv("HERMES_MANAGED", "")
	t.Setenv("HERMES_DASHBOARD_PORTAL_URL", "")
	for _, k := range basicOverrides {
		t.Setenv(k, "")
	}
	return dir
}
func TestDashboardPasswordRotatesHash(t *testing.T) {
	credentialHome(t)
	initial := "dashboard:\n  basic_auth:\n    password: obsolete\nplugins:\n  disabled: [basic, dashboard_auth/basic, other]\n"
	if err := os.WriteFile(home.ConfigPath(), []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	keep := "KEEP=\"first\nHERMES_DASHBOARD_BASIC_AUTH_PASSWORD=inside\nlast\"\n"
	if err := os.WriteFile(home.EnvPath(), []byte(keep+"export HERMES_DASHBOARD_BASIC_AUTH_USERNAME=operator\n'HERMES_DASHBOARD_BASIC_AUTH_PASSWORD'=\"old\nvalue\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	secret := ""
	for _, text := range []string{"test-only-value  ", "test-only-新"} {
		rc, so, se := runWithStdin(text+"\r\nignored", "dashboard", "password", "--password-stdin")
		if rc != 0 || se != "" || strings.Contains(so+se, text) {
			t.Fatalf("rotation returned %d", rc)
		}
		cfg, e := config.LoadUser(home.ConfigPath())
		if e != nil {
			t.Fatal(e)
		}
		get := func(k string) string {
			v, _ := config.GetNested(cfg, []string{"dashboard", "basic_auth", k})
			s, _ := v.(string)
			return s
		}
		if get("username") != "operator" || get("password") != "" || len(get("secret")) < 40 {
			t.Fatal("bad credentials")
		}
		if secret != "" && get("secret") != secret {
			t.Fatal("signing secret changed")
		}
		secret = get("secret")
		hash := strings.Split(get("password_hash"), "$")
		if len(hash) != 6 || strings.Join(hash[:4], "$") != "scrypt$16384$8$1" {
			t.Fatal("hash format")
		}
		salt, _ := base64.StdEncoding.DecodeString(hash[4])
		want, _ := base64.StdEncoding.DecodeString(hash[5])
		got, _ := scrypt.Key([]byte(text), salt, 16384, 8, 1, 32)
		if len(salt) != 16 || !bytes.Equal(got, want) {
			t.Fatal("hash mismatch")
		}
		b, _ := os.ReadFile(home.EnvPath())
		if string(b) != keep {
			t.Fatal("unrelated .env assignment changed")
		}
		b, _ = os.ReadFile(home.ConfigPath())
		if strings.Contains(string(b), text) || strings.Contains(string(b), "obsolete") || strings.Contains(string(b), "dashboard_auth/basic") {
			t.Fatal("plaintext or disabled plugin remained")
		}
	}
}
func TestDashboardInvalidPasswordNoWrite(t *testing.T) {
	credentialHome(t)
	for _, v := range []string{"\n", "\xff\n", strings.Repeat("x", 1025)} {
		if rc, _, _ := runWithStdin(v, "dashboard", "password", "--password-stdin"); rc != 2 {
			t.Fatal(rc)
		}
		if _, e := os.Stat(home.ConfigPath()); !os.IsNotExist(e) {
			t.Fatal("wrote config")
		}
	}
}
func TestDashboardRegisterReusesClient(t *testing.T) {
	dir := credentialHome(t)
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step := count.Add(1)
		var fields map[string]string
		if r.Method != "POST" || r.URL.Path != "/api/oauth/self-hosted-client" || r.Header.Get("Authorization") != "Bearer test-only-portal" || json.NewDecoder(r.Body).Decode(&fields) != nil {
			t.Error("bad registration")
			w.WriteHeader(400)
			return
		}
		if step == 1 && fields["name"] != "host" || step == 2 && (fields["client_id"] != "client-1" || fields["name"] != "") {
			t.Error("registration identity changed")
		}
		fmt.Fprint(w, `{"client_id":"client-1","name":"host"}`)
	}))
	defer srv.Close()
	data := fmt.Sprintf(`{"version":1,"providers":{"nous":{"access_token":"test-only-portal","expires_at":"2099-12-31T00:00:00Z","portal_base_url":%q}}}`, srv.URL)
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	for _, argv := range [][]string{{"--name", "host", "--redirect-uri", "https://example.invalid/auth/callback"}, nil} {
		rc, out, se := run(append([]string{"dashboard", "register"}, argv...)...)
		if rc != 0 || strings.Contains(out+se, "test-only-portal") {
			t.Fatalf("register returned %d", rc)
		}
	}
	if rc, _, _ := run("dashboard", "register", "--portal-url", srv.URL+"/other"); rc == 0 || count.Load() != 2 {
		t.Fatal("wrong issuer accepted")
	}
	env := dotenv.ParseFile(home.EnvPath())
	if env["HERMES_DASHBOARD_OAUTH_CLIENT_ID"] != "client-1" || env["HERMES_DASHBOARD_PORTAL_URL"] != srv.URL || env["HERMES_DASHBOARD_PUBLIC_URL"] != "https://example.invalid" {
		t.Fatal("missing public configuration")
	}
}
