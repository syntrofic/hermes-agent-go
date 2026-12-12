package oauth_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
)

func TestFormatDeviceInstructions(t *testing.T) {
	got := oauth.FormatDeviceInstructions("https://example.test/verify", "ABCD-1234")
	if !strings.Contains(got, "Open: https://example.test/verify") || !strings.Contains(got, "ABCD-1234") {
		t.Fatalf("%q", got)
	}
}

func TestLoginXAIDeviceCode(t *testing.T) {
	home := t.TempDir()
	store := oauth.StoreAt(home, home)
	srv := httpxtest.New(t)
	pending := 1
	srv.Handle("POST", "/oauth2/device/code", httpxtest.JSON(http.StatusOK, map[string]any{
		"device_code": "TESTONLY-dc", "user_code": "WDYK-XAI1",
		"verification_uri": "https://auth.x.ai/device", "verification_uri_complete": "https://auth.x.ai/device?user_code=WDYK-XAI1",
		"expires_in": 600, "interval": 1,
	}))
	srv.Handle("POST", "/oauth2/token", httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		body := string(rec.Body)
		if !strings.Contains(body, "device_code=TESTONLY-dc") {
			t.Errorf("body=%q", body)
		}
		if pending > 0 {
			pending--
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "authorization_pending"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "TESTONLY-xai-at", "refresh_token": "TESTONLY-xai-rt", "token_type": "Bearer",
		})
	}))
	clock := &oauth.FakeClock{}
	var out bytes.Buffer
	res, err := oauth.LoginXAI(context.Background(), oauth.LoginXAIOpts{
		Store: store, DeviceCodeURL: srv.URL + "/oauth2/device/code", TokenURL: srv.URL + "/oauth2/token",
		Clock: clock, Out: &out, Now: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Provider != "xai-oauth" {
		t.Fatalf("%+v", res)
	}
	if !strings.Contains(out.String(), "WDYK-XAI1") {
		t.Fatalf("instructions missing: %s", out.String())
	}
	creds, err := oauth.ResolveRuntimeCredentials("xai-oauth", oauth.RuntimeOpts{Store: store})
	if err != nil || creds.APIKey != "TESTONLY-xai-at" {
		t.Fatalf("creds=%+v err=%v", creds, err)
	}
}

func TestLoginNousDeviceCode(t *testing.T) {
	home := t.TempDir()
	store := oauth.StoreAt(home, home)
	srv := httpxtest.New(t)
	srv.Handle("POST", "/api/oauth/device/code", httpxtest.JSON(http.StatusOK, map[string]any{
		"device_code": "TESTONLY-nous-dc", "user_code": "NOUS-CODE",
		"verification_uri": "https://portal.test/device", "verification_uri_complete": "https://portal.test/device?c=NOUS-CODE",
		"expires_in": 300, "interval": 1,
	}))
	srv.Handle("POST", "/api/oauth/token", httpxtest.JSON(http.StatusOK, map[string]any{
		"access_token": "TESTONLY-nous-at", "refresh_token": "TESTONLY-nous-rt",
		"expires_in": 3600, "token_type": "Bearer",
	}))
	clock := &oauth.FakeClock{}
	var out bytes.Buffer
	res, err := oauth.LoginNous(context.Background(), oauth.LoginNousOpts{
		Store: store, PortalBaseURL: srv.URL, DeviceCodeURL: srv.URL + "/api/oauth/device/code",
		TokenURL: srv.URL + "/api/oauth/token", Clock: clock, Out: &out,
		Now: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Provider != "nous" || !strings.Contains(out.String(), "NOUS-CODE") {
		t.Fatalf("res=%+v out=%s", res, out.String())
	}
	creds, err := oauth.ResolveRuntimeCredentials("nous", oauth.RuntimeOpts{
		Store: store, Now: time.Date(2026, 6, 1, 0, 5, 0, 0, time.UTC),
	})
	if err != nil || creds.APIKey != "TESTONLY-nous-at" {
		t.Fatalf("creds=%+v err=%v", creds, err)
	}
}

func TestRequestDeviceCodeMissingFields(t *testing.T) {
	srv := httpxtest.New(t)
	srv.Handle("POST", "/device", httpxtest.JSON(http.StatusOK, map[string]any{"device_code": "x"}))
	_, err := oauth.RequestDeviceCode(context.Background(), oauth.RequestDeviceCodeOpts{
		URL: srv.URL + "/device", ClientID: "cid",
	})
	if err == nil || !strings.Contains(err.Error(), "missing fields") {
		t.Fatalf("err=%v", err)
	}
}

func TestLoginMinimaxUserCode(t *testing.T) {
	home := t.TempDir()
	store := oauth.StoreAt(home, home)
	srv := httpxtest.New(t)
	pending := 1
	srv.Handle("POST", "/oauth/code", httpxtest.JSON(http.StatusOK, map[string]any{
		"user_code": "MM-CODE", "verification_uri": "https://minimax.test/verify",
		"expired_in": 600, "interval": 2000, "state": "TESTONLY-state",
	}))
	srv.Handle("POST", "/oauth/token", httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		body := string(rec.Body)
		if !strings.Contains(body, "user_code=MM-CODE") {
			t.Errorf("body=%q", body)
		}
		w.Header().Set("Content-Type", "application/json")
		if pending > 0 {
			pending--
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "pending"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success", "access_token": "TESTONLY-mm-at", "refresh_token": "TESTONLY-mm-rt",
			"expired_in": 3600, "token_type": "Bearer",
		})
	}))
	clock := &oauth.FakeClock{}
	var out bytes.Buffer
	res, err := oauth.LoginMinimax(context.Background(), oauth.LoginMinimaxOpts{
		Store: store, PortalBaseURL: srv.URL, InferenceBaseURL: srv.URL + "/anthropic",
		FixedVerifier: "TESTONLY-verifier", FixedChallenge: "TESTONLY-challenge", FixedState: "TESTONLY-state",
		Clock: clock, Out: &out, Now: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Provider != "minimax-oauth" || !strings.Contains(out.String(), "MM-CODE") {
		t.Fatalf("res=%+v out=%s", res, out.String())
	}
	creds, err := oauth.ResolveRuntimeCredentials("minimax-oauth", oauth.RuntimeOpts{
		Store: store, Now: time.Date(2026, 6, 1, 0, 5, 0, 0, time.UTC),
	})
	if err != nil || creds.APIKey != "TESTONLY-mm-at" {
		t.Fatalf("creds=%+v err=%v", creds, err)
	}
}

func TestLoginCodexDeviceCode(t *testing.T) {
	home := t.TempDir()
	store := oauth.StoreAt(home, home)
	srv := httpxtest.New(t)
	pending := 1
	srv.Handle("POST", "/api/accounts/deviceauth/usercode", httpxtest.JSON(http.StatusOK, map[string]any{
		"user_code": "CODEX1", "device_auth_id": "TESTONLY-daid", "interval": 1,
	}))
	srv.Handle("POST", "/api/accounts/deviceauth/token", httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		if pending > 0 {
			pending--
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"authorization_code": "TESTONLY-ac", "code_verifier": "TESTONLY-cv",
		})
	}))
	srv.Handle("POST", "/oauth/token", httpxtest.JSON(http.StatusOK, map[string]any{
		"access_token": "TESTONLY-codex-at", "refresh_token": "TESTONLY-codex-rt",
	}))
	clock := &oauth.FakeClock{}
	var out bytes.Buffer
	res, err := oauth.LoginCodex(context.Background(), oauth.LoginCodexOpts{
		Store: store, Issuer: srv.URL, TokenURL: srv.URL + "/oauth/token",
		Clock: clock, Out: &out, Now: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Provider != "openai-codex" || !strings.Contains(out.String(), "CODEX1") {
		t.Fatalf("res=%+v out=%s", res, out.String())
	}
	creds, err := oauth.ResolveRuntimeCredentials("openai-codex", oauth.RuntimeOpts{
		Store: store, Now: time.Date(2026, 6, 1, 0, 5, 0, 0, time.UTC),
	})
	if err != nil || creds.APIKey != "TESTONLY-codex-at" {
		t.Fatalf("creds=%+v err=%v", creds, err)
	}
}

func TestLoginQwenFromCLIFile(t *testing.T) {
	home := t.TempDir()
	store := oauth.StoreAt(home, home)
	qdir := filepath.Join(home, ".qwen")
	if err := os.MkdirAll(qdir, 0o700); err != nil {
		t.Fatal(err)
	}
	credsPath := filepath.Join(qdir, "oauth_creds.json")
	raw, _ := json.Marshal(map[string]any{
		"access_token": "TESTONLY-qwen-at", "refresh_token": "TESTONLY-qwen-rt",
		"resource_url": "portal.qwen.ai", "expiry_date": time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC).UnixMilli(),
	})
	if err := os.WriteFile(credsPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	res, err := oauth.LoginQwen(oauth.LoginQwenOpts{Store: store, Home: home, Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	if res.Provider != "qwen-oauth" {
		t.Fatalf("%+v", res)
	}
	creds, err := oauth.ResolveRuntimeCredentials("qwen-oauth", oauth.RuntimeOpts{
		Store: store, Now: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil || creds.APIKey != "TESTONLY-qwen-at" {
		t.Fatalf("creds=%+v err=%v", creds, err)
	}
}

func TestLoginQwenMissingCLIFile(t *testing.T) {
	home := t.TempDir()
	store := oauth.StoreAt(home, home)
	_, err := oauth.LoginQwen(oauth.LoginQwenOpts{Store: store, Home: home})
	if err == nil || !strings.Contains(err.Error(), "discontinued") {
		t.Fatalf("err=%v", err)
	}
}

func TestLoginAnthropicPKCE(t *testing.T) {
	home := t.TempDir()
	store := oauth.StoreAt(home, home)
	srv := httpxtest.New(t)
	srv.Handle("POST", "/v1/oauth/token", httpxtest.JSON(http.StatusOK, map[string]any{
		"access_token": "TESTONLY-anth-at", "refresh_token": "TESTONLY-anth-rt", "expires_in": 3600,
	}))
	var out bytes.Buffer
	in := strings.NewReader("TESTONLY-code#TESTONLY-state\n")
	res, err := oauth.LoginAnthropic(context.Background(), oauth.LoginAnthropicOpts{
		Store: store, TokenURLs: []string{srv.URL + "/v1/oauth/token"},
		FixedVerifier: "TESTONLY-verifier", FixedChallenge: "TESTONLY-challenge", FixedState: "TESTONLY-state",
		In: in, Out: &out, Now: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Provider != "anthropic" || res.Source != "hermes_pkce" {
		t.Fatalf("%+v", res)
	}
	if !strings.Contains(out.String(), "claude.ai/oauth/authorize") {
		t.Fatalf("instructions: %s", out.String())
	}
	raw, err := os.ReadFile(filepath.Join(home, ".anthropic_oauth.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "TESTONLY-anth-at") {
		t.Fatalf("oauth file: %s", raw)
	}
	pool, err := store.ReadCredentialPoolFor("anthropic")
	if err != nil || len(pool) == 0 {
		t.Fatalf("pool=%v err=%v", pool, err)
	}
}

func TestLoginAnthropicStateMismatch(t *testing.T) {
	home := t.TempDir()
	store := oauth.StoreAt(home, home)
	_, err := oauth.LoginAnthropic(context.Background(), oauth.LoginAnthropicOpts{
		Store: store, FixedVerifier: "v", FixedChallenge: "c", FixedState: "expected",
		In: strings.NewReader("code#wrong\n"), Out: io.Discard,
	})
	if err == nil || !strings.Contains(err.Error(), "state mismatch") {
		t.Fatalf("err=%v", err)
	}
}

func TestLoginOpenRouterPKCE(t *testing.T) {
	home := t.TempDir()
	store := oauth.StoreAt(home, home)
	srv := httpxtest.New(t)
	srv.Handle("POST", "/api/v1/auth/keys", httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		var body map[string]any
		_ = json.Unmarshal(rec.Body, &body)
		if body["code"] != "TESTONLY-or-code" || body["code_verifier"] != "TESTONLY-verifier" {
			t.Fatalf("%v", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"key": "sk-or-v1-TESTONLY"})
	}))
	var out bytes.Buffer
	res, err := oauth.LoginOpenRouter(context.Background(), oauth.LoginOpenRouterOpts{
		Store: store, KeysURL: srv.URL + "/api/v1/auth/keys", AuthURL: srv.URL + "/auth",
		Verifier: "TESTONLY-verifier", In: strings.NewReader("TESTONLY-or-code\n"), Out: &out,
		Now: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Provider != "openrouter" || res.Source != "oauth" {
		t.Fatalf("%+v", res)
	}
	if !strings.Contains(out.String(), "openrouter") && !strings.Contains(out.String(), "/auth") {
		t.Fatalf("instructions: %s", out.String())
	}
	pool, err := store.ReadCredentialPoolFor("openrouter")
	if err != nil || len(pool) == 0 {
		t.Fatalf("pool=%v err=%v", pool, err)
	}
}
