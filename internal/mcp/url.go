package mcp

import (
	"fmt"
	"net/url"
	"strings"
)

// pythonRepr is a single-quoted Python-style repr used in official InvalidMcpUrlError details.
func pythonRepr(s string) string {
	escaped := strings.ReplaceAll(s, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `'`, `\'`)
	return "'" + escaped + "'"
}

func pythonTypeName(v any) string {
	if v == nil {
		return "NoneType"
	}
	switch v.(type) {
	case string:
		return "str"
	case bool:
		return "bool"
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return "int"
	case float32, float64:
		return "float"
	case []any, []string:
		return "list"
	case map[string]any:
		return "dict"
	default:
		return fmt.Sprintf("%T", v)
	}
}

// RedactURLCredentials masks userinfo so typography never prints a password or token.
func RedactURLCredentials(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		// Fall back to a conservative mask when parse fails but userinfo is visible.
		if i := strings.Index(raw, "://"); i >= 0 {
			rest := raw[i+3:]
			if at := strings.Index(rest, "@"); at >= 0 {
				return raw[:i+3] + "***@" + rest[at+1:]
			}
		}
		return raw
	}
	u.User = url.UserPassword("***", "***")
	return u.String()
}

func invalidURL(serverName, detail string) error {
	return fmt.Errorf("Invalid MCP URL for '%s': %s", serverName, RedactURLCredentials(detail))
}

// ValidateRemoteURL is official _validate_remote_mcp_url typography.
// It never dials. HTTP/SSE connect stays unimplemented in this slice.
func ValidateRemoteURL(serverName string, raw any) (string, error) {
	s, ok := raw.(string)
	if !ok {
		return "", invalidURL(serverName, fmt.Sprintf("expected a string, got %s", pythonTypeName(raw)))
	}
	stripped := strings.TrimSpace(s)
	if stripped == "" {
		return "", invalidURL(serverName, "empty url")
	}
	parsed, err := url.Parse(stripped)
	if err != nil {
		return "", invalidURL(serverName, fmt.Sprintf("%s (%s)", pythonRepr(stripped), err.Error()))
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", invalidURL(serverName, fmt.Sprintf("scheme must be http or https, got %s (%s)", pythonRepr(parsed.Scheme), pythonRepr(stripped)))
	}
	if parsed.Host == "" {
		return "", invalidURL(serverName, fmt.Sprintf("missing host (%s)", pythonRepr(stripped)))
	}
	if parsed.Hostname() == "" {
		return "", invalidURL(serverName, fmt.Sprintf("missing hostname (%s)", pythonRepr(stripped)))
	}
	return stripped, nil
}

// ErrHTTPTransport is returned when a valid remote URL is configured: this
// slice validates the official URL shape but never dials untrusted remotes.
var ErrHTTPTransport = fmt.Errorf("HTTP/SSE MCP transport is not implemented yet in hermes-agent-go")
