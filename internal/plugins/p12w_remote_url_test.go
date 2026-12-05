package plugins

import (
	"strings"
	"testing"
)

func TestValidateRemoteURLAccepts(t *testing.T) {
	ok := []string{
		"http://localhost:8000/mcp",
		"http://127.0.0.1/mcp",
		"http://[::1]:9000/mcp",
		"https://remote.example.test/mcp",
		"https://bare.example.test/mcp",
	}
	for _, u := range ok {
		got, err := validateRemoteURL(u)
		if err != nil || got != u {
			t.Fatalf("accept %s: got %q err=%v", labelURL(u), got, err)
		}
	}
}

func TestValidateRemoteURLRejects(t *testing.T) {
	cases := []struct {
		url  string
		want string
	}{
		{"", "url must be a non-empty string"},
		{"ftp://example.test/mcp", "url scheme must be http or https"},
		{"https://TESTONLY:TESTONLY@example.test/mcp", "url must not contain user information"},
		{"https://example.test/mcp#fragment", "url must not contain a fragment"},
		{"http://example.test/mcp", "non-loopback url must use https"},
		{"http://10.0.0.5/mcp", "non-loopback url must use https"},
		{"https:///mcp", "url must have a host"},
	}
	for _, c := range cases {
		_, err := validateRemoteURL(c.url)
		if err == nil || err.Error() != c.want {
			t.Fatalf("%s: got %v want %q", labelURL(c.url), err, c.want)
		}
	}
}

// labelURL classifies fixture URLs without echoing userinfo/secrets.
func labelURL(u string) string {
	switch {
	case u == "":
		return "empty"
	case strings.Contains(u, "@"):
		return "userinfo"
	case strings.Contains(u, "#"):
		return "fragment"
	case strings.HasPrefix(u, "ftp:"):
		return "ftp"
	case strings.HasPrefix(u, "http://example."):
		return "http-nonloopback-name"
	case strings.HasPrefix(u, "http://10."):
		return "http-nonloopback-ip"
	case u == "https:///mcp":
		return "empty-host"
	default:
		if len(u) > 24 {
			return u[:24] + "…"
		}
		return u
	}
}

func TestValidateHeadersParity(t *testing.T) {
	if !validateHeaders(nil) {
		t.Fatal("nil ok")
	}
	if !validateHeaders(map[string]any{"X-Tenant": "public-tenant"}) {
		t.Fatal("valid header")
	}
	if validateHeaders(map[string]any{"X-Tenant": "a", "x-tenant": "b"}) {
		t.Fatal("duplicate case-insensitive names")
	}
	if validateHeaders(map[string]any{"Bad Name": "x"}) {
		t.Fatal("bad name")
	}
	if validateHeaders(map[string]any{"X-Tenant": "a\nb"}) {
		t.Fatal("CRLF value")
	}
	if validateHeaders([]any{"x"}) {
		t.Fatal("non-map")
	}
}

func TestValidateStreamableHTTPUnknownField(t *testing.T) {
	err := validateStreamableHTTP(map[string]any{
		"type": "streamable-http",
		"url":  "https://example.test/mcp",
		"extra": true,
	})
	if err == nil || err.Error() != "unknown remote field" {
		t.Fatalf("got %v", err)
	}
}

func TestValidateStreamableHTTPOK(t *testing.T) {
	err := validateStreamableHTTP(map[string]any{
		"type":    "streamable-http",
		"url":     "https://deploy.example.test/mcp",
		"headers": map[string]any{"X-Tenant": "public-tenant"},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = validateStreamableHTTP(map[string]any{
		"type": "streamable-http",
		"url":  "http://127.0.0.1:8000/mcp",
	})
	if err != nil {
		t.Fatal(err)
	}
}
