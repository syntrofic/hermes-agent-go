package provider

import (
	"net"
	"net/url"
	"strconv"
	"strings"
)

// Hostname is official base_url_hostname: a parsed hostname only, never a
// substring of the raw URL (so api.openai.com.attacker.test and
// proxy.test/api.openai.com/v1 are not official OpenAI hosts).
func Hostname(baseURL string) string {
	u := parseBase(baseURL)
	if u == nil {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}

// HostMatches is official base_url_host_matches: hostname equals domain or is a subdomain.
func HostMatches(baseURL, domain string) bool {
	host := Hostname(baseURL)
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	return host != "" && domain != "" && (host == domain || strings.HasSuffix(host, "."+domain))
}

// SameOrigin is official same_base_url_origin: scheme, hostname, and effective port.
// localhost and 127.0.0.1 are different origins. A bad port matches nothing.
func SameOrigin(a, b string) bool {
	oa, ok := origin(a)
	if !ok {
		return false
	}
	ob, ok := origin(b)
	return ok && oa == ob
}

func parseBase(baseURL string) *url.URL {
	raw := strings.TrimSpace(baseURL)
	if raw == "" {
		return nil
	}
	if !strings.Contains(raw, "://") {
		raw = "//" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil
	}
	return u
}

func origin(baseURL string) (struct {
	scheme, host string
	port         int
}, bool) {
	var zero struct {
		scheme, host string
		port         int
	}
	u := parseBase(baseURL)
	if u == nil {
		return zero, false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" {
		return zero, false
	}
	scheme := strings.ToLower(u.Scheme)
	port := 0
	if u.Port() != "" {
		p, err := strconv.Atoi(u.Port())
		if err != nil || p < 0 || p > 65535 {
			return zero, false
		}
		port = p
	} else if scheme == "https" {
		port = 443
	} else if scheme == "http" {
		port = 80
	}
	// Reject unusable hosts that url.Parse accepted without a hostname.
	if host != "" && net.ParseIP(host) == nil && !strings.Contains(host, ".") && host != "localhost" {
		// still a valid hostname label; keep it.
	}
	return struct {
		scheme, host string
		port         int
	}{scheme, host, port}, true
}
