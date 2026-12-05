package plugins_test

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestPortableStreamableHTTPAcceptsHTTPS(t *testing.T) {
	dir := writePortableMCP(t, "http-ok", map[string]any{
		"deploy": map[string]any{
			"type":    "streamable-http",
			"url":     "https://deploy.example.test/mcp",
			"headers": map[string]any{"X-Tenant": "public-tenant"},
		},
		"local": map[string]any{
			"type": "streamable-http",
			"url":  "http://127.0.0.1:8000/mcp",
		},
	}, nil)
	rep := plugins.ValidatePluginDir(dir)
	out := plugins.FormatValidate(rep)
	for _, w := range rep.Warnings {
		if strings.HasPrefix(w, "mcp:deploy:") || strings.HasPrefix(w, "mcp:local:") {
			t.Fatalf("unexpected remote diag: %q", w)
		}
	}
	if strings.Contains(out, "mcp:deploy:") || strings.Contains(out, "mcp:local:") {
		t.Fatalf("unexpected fail detail in %q", out)
	}
}

func TestPortableStreamableHTTPRejectsInvalidURL(t *testing.T) {
	cases := []struct {
		name, url, want string
	}{
		{"empty", "", "url must be a non-empty string"},
		{"ftp", "ftp://example.test/mcp", "url scheme must be http or https"},
		{"userinfo", "https://TESTONLY:TESTONLY@example.test/mcp", "url must not contain user information"},
		{"fragment", "https://example.test/mcp#fragment", "url must not contain a fragment"},
		{"http-name", "http://example.test/mcp", "non-loopback url must use https"},
		{"dup-header", "https://example.test/mcp", "invalid headers"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := map[string]any{"type": "streamable-http", "url": c.url}
			if c.name == "dup-header" {
				srv["headers"] = map[string]any{"X-Tenant": "a", "x-tenant": "b"}
			}
			dir := writePortableMCP(t, "http-bad-"+c.name, map[string]any{
				"remote": srv,
				"valid":  map[string]any{"type": "stdio", "command": "python"},
			}, nil)
			rep := plugins.ValidatePluginDir(dir)
			want := "mcp:remote: " + c.want
			found := false
			for _, w := range rep.Warnings {
				if w == want {
					found = true
				}
				// Never echo userinfo fixture material in assertions beyond want string.
				if strings.Contains(w, "TESTONLY:TESTONLY") {
					t.Fatalf("diag echoed userinfo: %q", w)
				}
			}
			if !found {
				// Also check FormatValidate / Checks for soft diags path
				out := plugins.FormatValidate(rep)
				if !strings.Contains(out, want) && !containsWarn(rep, want) {
					t.Fatalf("want %q; warnings=%v out=%q", want, rep.Warnings, out)
				}
			}
		})
	}
}

func containsWarn(rep *plugins.ValidationReport, want string) bool {
	for _, w := range rep.Warnings {
		if w == want {
			return true
		}
	}
	return false
}

func TestPortableStreamableHTTPUnknownField(t *testing.T) {
	dir := writePortableMCP(t, "http-extra", map[string]any{
		"remote": map[string]any{
			"type":  "streamable-http",
			"url":   "https://example.test/mcp",
			"extra": true,
		},
	}, nil)
	rep := plugins.ValidatePluginDir(dir)
	want := "mcp:remote: unknown remote field"
	if !containsWarn(rep, want) {
		out := plugins.FormatValidate(rep)
		if !strings.Contains(out, want) {
			t.Fatalf("want %q; warnings=%v out=%q", want, rep.Warnings, out)
		}
	}
}
