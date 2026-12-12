package acp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
)

func TestSetModelLiveCatalogHTTPTest(t *testing.T) {
	home := p10cHome(t)
	s := httpxtest.New(t)
	s.Handle("GET", "/v1/models", httpxtest.JSON(200, map[string]any{
		"object": "list",
		"data": []map[string]any{
			{"id": "listed-model-a", "object": "model"},
			{"id": "listed-model-b", "object": "model"},
		},
	}))
	body := "model:\n  default: listed-model-a\n  provider: custom\n  base_url: " + s.URL + "/v1\n  api_key: TESTONLY-custom-key-0001\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	srv := &stdioServer{}
	frames := serveOn(t, srv, `{"jsonrpc":"2.0","id":1,"method":"session/new","params":{"cwd":"."}}`+"\n")
	sid := frames[0]["result"].(map[string]any)["sessionId"].(string)

	frames = serveOn(t, srv,
		`{"jsonrpc":"2.0","id":2,"method":"session/set_model","params":{"sessionId":`+mustJSON(t, sid)+`,"modelId":"listed-model-b"}}`+"\n"+
			`{"jsonrpc":"2.0","id":3,"method":"session/set_model","params":{"sessionId":`+mustJSON(t, sid)+`,"modelId":"not-in-live-listing"}}`+"\n")
	if _, hasErr := frames[0]["error"]; hasErr {
		t.Fatalf("listed model must succeed via live /v1/models: %#v", frames[0])
	}
	if res, _ := frames[0]["result"].(map[string]any); len(res) != 0 {
		t.Fatalf("success typography %#v", frames[0])
	}
	errObj := frames[1]["error"].(map[string]any)
	if errObj["code"].(float64) != -32602 {
		t.Fatalf("unlisted %#v", errObj)
	}
	details, _ := errObj["data"].(map[string]any)["details"].(string)
	if details != "Model `not-in-live-listing` was not found in this provider's model listing." {
		t.Fatalf("details %q", details)
	}
	reqs := s.RequestsTo("/v1/models")
	if len(reqs) == 0 {
		t.Fatal("expected live GET /v1/models")
	}
	if got := reqs[0].Header.Get("Authorization"); !strings.HasPrefix(got, "Bearer TESTONLY-") {
		t.Fatalf("authorization header missing/wrong (must not log key): present=%v", got != "")
	}
	// Persisted session model is the live-listed id.
	srv.mem.mu.Lock()
	got := srv.mem.sessions[sid].Model
	srv.mem.mu.Unlock()
	if got != "listed-model-b" {
		t.Fatalf("session model %q", got)
	}
}

func TestFetchProviderModelsHTTPParsesListing(t *testing.T) {
	s := httpxtest.New(t)
	s.Handle("GET", "/models", httpxtest.JSON(200, map[string]any{
		"data": []map[string]any{{"id": "models/gemini-pro"}, {"id": "plain"}},
	}))
	ids := fetchProviderModelsHTTP(context.Background(), s.URL, "TESTONLY-key", nil)
	if len(ids) != 2 || ids[0] != "gemini-pro" || ids[1] != "plain" {
		t.Fatalf("%#v", ids)
	}
}

func TestFetchProviderModelsHTTPUnreachableIsNil(t *testing.T) {
	s := httpxtest.New(t)
	s.Handle("GET", "/models", httpxtest.Status(500))
	if ids := fetchProviderModelsHTTP(context.Background(), s.URL, "TESTONLY-key", nil); ids != nil {
		t.Fatalf("want nil on non-2xx, got %#v", ids)
	}
}

func TestSetModelLiveCatalogInjectedFetch(t *testing.T) {
	home := p10cHome(t)
	body := "model:\n  default: cfg-default\n  provider: custom\n  base_url: http://127.0.0.1:9/v1\n  api_key: TESTONLY-custom-key-0001\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	prev := fetchProviderModels
	var called int
	fetchProviderModels = func(ctx context.Context, baseURL, apiKey string, headers map[string]string) []string {
		called++
		if !strings.Contains(baseURL, "127.0.0.1:9") {
			t.Fatalf("base %q", baseURL)
		}
		return []string{"live-only-model"}
	}
	t.Cleanup(func() { fetchProviderModels = prev })

	srv := &stdioServer{}
	frames := serveOn(t, srv, `{"jsonrpc":"2.0","id":1,"method":"session/new","params":{"cwd":"."}}`+"\n")
	sid := frames[0]["result"].(map[string]any)["sessionId"].(string)
	frames = serveOn(t, srv, `{"jsonrpc":"2.0","id":2,"method":"session/set_model","params":{"sessionId":`+mustJSON(t, sid)+`,"modelId":"live-only-model"}}`+"\n")
	if _, hasErr := frames[0]["error"]; hasErr || called == 0 {
		t.Fatalf("live-only must succeed via injected fetch (called=%d): %#v", called, frames[0])
	}
}
