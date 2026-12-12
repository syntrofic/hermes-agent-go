package gatewayattach

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/cron"
	"github.com/syntrofic/hermes-agent-go/internal/server"
)

func TestCronFireThroughPrivateGateway(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HERMES_PROFILE", "default")
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	b64 := base64.RawURLEncoding.EncodeToString
	sign := func(purpose, audience string, offset int64) string {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"purpose": purpose, "aud": audience, "iss": "local-test", "exp": time.Now().Unix() + offset})
		message := b64([]byte(`{"alg":"ES256","kid":"a"}`)) + "." + b64(raw)
		digest := sha256.Sum256([]byte(message))
		r, s, e := ecdsa.Sign(rand.Reader, key, digest[:])
		if e != nil {
			t.Fatal(e)
		}
		sig := append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
		return message + "." + b64(sig)
	}
	public, e := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if e != nil {
		t.Fatal(e)
	}
	writeSettings := func(dir, source string) {
		t.Helper()
		text := fmt.Sprintf("cron:\n  chronos:\n    expected_audience: sample\n    portal_url: local-test\n    nas_jwks_url: %q\n", source)
		if e := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
	}
	token := sign("cron_fire", "sample", 600)
	writeSettings(home, string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: public})))
	if !cron.VerifyFireToken(t.Context(), home, token) {
		t.Fatal("inline key rejected")
	}
	profile := filepath.Join(home, "profiles", "secondary")
	if e = os.MkdirAll(profile, 0700); e != nil {
		t.Fatal(e)
	}
	writeSettings(profile, "untrusted")
	if !cron.VerifyFireToken(t.Context(), profile, token) {
		t.Fatal("root trust configuration not used")
	}
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("bearer reached key endpoint")
		}
		json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]string{"kid": "a", "alg": "ES256", "kty": "EC", "crv": "P-256", "x": b64(key.X.Bytes()), "y": b64(key.Y.Bytes())}}})
	}))
	defer jwks.Close()
	writeSettings(home, jwks.URL)
	dashboard, e := server.Listen(server.Options{Host: "127.0.0.1", Token: "fake-session", ForwardCronFire: ForwardCronFire})
	if e != nil {
		t.Fatal(e)
	}
	defer dashboard.Close()
	fire := func(bearer, text string, status int, want string) {
		t.Helper()
		req, e := http.NewRequest("POST", "http://"+dashboard.Addr()+"/api/cron/fire", strings.NewReader(text))
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("Authorization", "Bearer "+bearer)
		reply, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer reply.Body.Close()
		var got map[string]any
		if e = json.NewDecoder(reply.Body).Decode(&got); e != nil || reply.StatusCode != status || want != "" && got["status"] != want || status == 503 && reply.Header.Get("Retry-After") != "60" {
			t.Fatalf("got %d %v (%v), want %d %s", reply.StatusCode, got, e, status, want)
		}
	}
	for _, bad := range []string{"fake-session", token + "bad", sign("other", "sample", 600), sign("cron_fire", "another", 600), sign("cron_fire", "sample", -100)} {
		fire(bad, "{}", 401, "")
	}
	fire(token, "{}", 400, "")
	fire(token, `{"job_id":"missing"}`, 200, "gone")
	if e = os.MkdirAll(filepath.Join(home, "scripts"), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(home, "scripts", "hello.sh"), []byte("printf 'receipt\\n'"), 0600); e != nil {
		t.Fatal(e)
	}
	store := cron.NewStore(home)
	job, e := store.Create(cron.CreateOpts{Schedule: "every 2h", Script: "hello.sh", NoAgent: true, Now: time.Now().Add(-121 * time.Minute)})
	if e != nil {
		t.Fatal(e)
	}
	payload := fmt.Sprintf(`{"job_id":%q,"fire_at":%q}`, job.ID, job.NextRunAt)
	fire(token, payload, 503, "")
	saved, e := os.ReadFile(store.JobsPath())
	if e != nil || strings.Contains(string(saved), token) || !strings.Contains(string(saved), "last_fire_error") {
		t.Fatal("redacted failure missing")
	}
	path := filepath.Join(home, "gateway_state.json")
	if e = os.WriteFile(path, []byte(`{"desired_state":"stopped"}`), 0600); e != nil {
		t.Fatal(e)
	}
	fire(token, payload, 200, "gateway_stopped")
	if e = os.Remove(path); e != nil {
		t.Fatal(e)
	}
	owner, e := StartRuntime(home)
	if e != nil {
		t.Fatal(e)
	}
	defer owner.Stop()
	if code, _ := ForwardCronFire(home, job.ID, "fake-session", ""); code != 401 {
		t.Fatalf("direct gateway status %d", code)
	}
	fire(token, payload, 202, "accepted")
	fire(token, payload, 200, "duplicate")
	deadline := time.Now().Add(5 * time.Second)
	for {
		rows, e := store.ListExecutions(&job.ID, 10)
		if e != nil {
			t.Fatal(e)
		}
		if len(rows) == 1 && rows[0]["status"] == "completed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected one run, got %v", rows)
		}
		time.Sleep(20 * time.Millisecond)
	}
	fire(token, payload, 200, "duplicate")
}
