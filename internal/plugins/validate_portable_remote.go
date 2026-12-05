package plugins

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
)

// Official Agent Plugins v1 remote MCP fields / header names.
var (
	remoteFields   = map[string]bool{"type": true, "url": true, "headers": true}
	headerNameRE   = regexp.MustCompile(`^[!#$%&'*+\-.^_` + "`" + `|~0-9A-Za-z]+$`)
)

// validateRemoteURL is official _validate_remote_url (no network, no expansion).
func validateRemoteURL(raw any) (string, error) {
	s, ok := raw.(string)
	if !ok || s == "" {
		return "", fmt.Errorf("url must be a non-empty string")
	}
	parsed, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("url is not parseable: %v", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("url scheme must be http or https")
	}
	if parsed.User != nil {
		return "", fmt.Errorf("url must not contain user information")
	}
	if parsed.Fragment != "" {
		return "", fmt.Errorf("url must not contain a fragment")
	}
	host := parsed.Hostname()
	if host == "" {
		return "", fmt.Errorf("url must have a host")
	}
	if scheme == "http" && !isLoopbackHost(host) {
		return "", fmt.Errorf("non-loopback url must use https")
	}
	return s, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// validateHeaders is official _validate_headers.
func validateHeaders(headers any) bool {
	if headers == nil {
		return true
	}
	m, ok := headers.(map[string]any)
	if !ok {
		return false
	}
	seen := map[string]bool{}
	for name, val := range m {
		if !headerNameRE.MatchString(name) {
			return false
		}
		lower := strings.ToLower(name)
		if seen[lower] {
			return false
		}
		seen[lower] = true
		vs, ok := val.(string)
		if !ok || strings.ContainsAny(vs, "\r\n") {
			return false
		}
	}
	return true
}

// validateStreamableHTTP is official _translate_remote validation for validate admission
// (no dial; does not mkdir or spawn). Success admits the server name.
func validateStreamableHTTP(cfg map[string]any) error {
	for k := range cfg {
		if !remoteFields[k] {
			return fmt.Errorf("unknown remote field")
		}
	}
	if _, err := validateRemoteURL(cfg["url"]); err != nil {
		return err
	}
	if !validateHeaders(cfg["headers"]) {
		return fmt.Errorf("invalid headers")
	}
	return nil
}
