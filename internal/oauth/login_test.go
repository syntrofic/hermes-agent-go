package oauth_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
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
