package accountusage

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

type mockTransport func(*http.Request) (*http.Response, error)

func (m mockTransport) RoundTrip(r *http.Request) (*http.Response, error) { return m(r) }

func TestAccountUsageMatchesOfficial(t *testing.T) {
	data, e := os.ReadFile("../../testdata/golden/account_usage.json")
	if e != nil {
		t.Fatal(e)
	}
	var doc []struct {
		Provider, Text, Document string
		Payload                  object
	}
	if e = json.Unmarshal(data, &doc); e != nil || len(doc) != 5 {
		t.Fatalf("fixture: %v", e)
	}
	old := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = old })
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, row := range doc {
		c := Client{Now: func() time.Time { return now }, Transport: mockTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer sk-ant-oat-TESTONLY" {
				t.Fatal("bad request")
			}
			payload := row.Payload
			switch row.Provider {
			case "openrouter":
				payload = object{"data": payload[strings.TrimPrefix(r.URL.Path, "/")]}
			case "anthropic":
				if r.URL.Path != "/api/oauth/usage" || r.Header.Get("anthropic-beta") != "oauth-2025-04-20" {
					t.Fatal("bad anthropic route")
				}
			case "openai-codex":
				if r.URL.Path != "/api/codex/usage" || r.Header.Get("User-Agent") != "codex-cli" {
					t.Fatal("bad codex route")
				}
			}
			body, _ := json.Marshal(payload)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
		})}
		snap, e := c.Fetch(context.Background(), row.Provider, Credential{Token: "sk-ant-oat-TESTONLY", BaseURL: "https://mock.invalid"})
		if e != nil || snap.JSON() != row.Document || snap.Render(now) != row.Text {
			t.Errorf("%s %v\ngot:\n%s\n%s\nwant:\n%s\n%s", row.Provider, e, snap.JSON(), snap.Render(now), row.Document, row.Text)
		}
	}
}
func TestAccountUsageSafeErrors(t *testing.T) {
	c := Client{Transport: mockTransport(func(r *http.Request) (*http.Response, error) { return nil, errors.New("TESTONLY_SECRET") })}
	if _, e := c.Fetch(context.Background(), "openai-codex", Credential{Token: "TESTONLY_SECRET"}); e == nil || e.Error() != "ConnectError" {
		t.Fatalf("unsafe error %v", e)
	}
	c.Transport = mockTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 403, Status: "TESTONLY_SECRET", Body: io.NopCloser(strings.NewReader("TESTONLY_SECRET"))}, nil
	})
	if _, e := c.Fetch(context.Background(), "openai-codex", Credential{Token: "TESTONLY_SECRET"}); e == nil || e.Error() != "HTTPStatusError: HTTP 403 Forbidden" {
		t.Fatalf("unsafe status %v", e)
	}
}
