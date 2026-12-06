package oauth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func TestRefreshAnthropicPure(t *testing.T) {
	srv := httpxtest.New(t)
	srv.Handle("POST", "/v1/oauth/token", httpxtest.JSON(http.StatusOK, map[string]any{
		"access_token": "TESTONLY-new-at", "refresh_token": "TESTONLY-new-rt", "expires_in": 3600,
	}))
	got, err := oauth.RefreshAnthropicPure(context.Background(), oauth.AnthropicRefreshOpts{
		RefreshToken: "TESTONLY-old-rt",
		TokenURLs:    []string{srv.URL + "/v1/oauth/token"},
		Now:          time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.AccessToken != "TESTONLY-new-at" || got.RefreshToken != "TESTONLY-new-rt" {
		t.Fatalf("%+v", got)
	}
	reqs := srv.Requests()
	if len(reqs) != 1 || reqs[0].Header.Get("User-Agent") != oauth.AnthropicOAuthTokenUA {
		t.Fatalf("reqs=%+v", reqs)
	}
}

func TestResolveNousFromStoreAndRefresh(t *testing.T) {
	home := t.TempDir()
	store := oauth.StoreAt(home, home)
	state := pyval.NewMap()
	state.Set("access_token", "TESTONLY-old-nous")
	state.Set("refresh_token", "TESTONLY-nous-rt")
	state.Set("expires_at", "2020-01-01T00:00:00Z")
	state.Set("inference_base_url", "https://inference-api.nousresearch.com/v1")
	if err := store.SaveActiveProviderState("nous", state); err != nil {
		t.Fatal(err)
	}
	srv := httpxtest.New(t)
	srv.Handle("POST", "/oauth/token", httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		body := string(rec.Body)
		if !strings.Contains(body, "grant_type=refresh_token") || !strings.Contains(body, "refresh_token=TESTONLY-nous-rt") {
			t.Errorf("body=%q", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "TESTONLY-fresh-nous", "refresh_token": "TESTONLY-nous-rt2", "expires_in": 7200,
		})
	}))
	creds, err := oauth.ResolveRuntimeCredentials("nous", oauth.RuntimeOpts{
		Store: store, TokenURL: srv.URL + "/oauth/token", ForceRefresh: true,
		Now: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if creds.APIKey != "TESTONLY-fresh-nous" || creds.Provider != "nous" {
		t.Fatalf("%+v", creds)
	}
}

func TestProviderResolveOAuthUsesStore(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HERMES_INFERENCE_MODEL", "test-model")
	store := oauth.StoreAt(home, home)
	state := pyval.NewMap()
	tokens := pyval.NewMap()
	tokens.Set("access_token", "TESTONLY-codex-at")
	tokens.Set("refresh_token", "TESTONLY-codex-rt")
	state.Set("tokens", tokens)
	state.Set("last_refresh", "2030-01-01T00:00:00Z")
	if err := store.SaveActiveProviderState("openai-codex", state); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(home, "config.yaml"), []byte("model:\n  default: test-model\n  provider: openai-codex\n"), 0o600)
	rt, err := provider.Resolve(provider.Input{Requested: "openai-codex", Model: "test-model"})
	if err != nil {
		t.Fatal(err)
	}
	if rt.APIKey != "TESTONLY-codex-at" || rt.APIMode != provider.APIModeResponses {
		t.Fatalf("%+v", rt)
	}
}
