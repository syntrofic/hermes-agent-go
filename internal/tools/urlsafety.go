package tools

import (
	"net"
	"net/url"
	"strings"
	"unicode"
)

// Official utils/url_safety.py floor: only http(s); private/internal/metadata
// blocked; ambiguous authorities fail closed. allow_private_urls stays off.

var metadataHostnames = map[string]bool{
	"metadata.google.internal": true,
	"metadata.goog":            true,
}

func mustCIDR(s string) *net.IPNet {
	_, n, err := net.ParseCIDR(s)
	if err != nil {
		panic(err)
	}
	return n
}

var (
	cgnatNet          = mustCIDR("100.64.0.0/10")
	linkLocalV4       = mustCIDR("169.254.0.0/16")
	alwaysBlockedNets = []*net.IPNet{
		mustCIDR("169.254.0.0/16"),
		// IPv4-mapped link-local checked via embedded IPv4
		mustCIDR("100::/64"),
		mustCIDR("2001:2::/48"),
		mustCIDR("2001:20::/28"),
		mustCIDR("fec0::/10"),
	}
	metadataIPs = []net.IP{
		net.ParseIP("169.254.169.254"),
		net.ParseIP("169.254.170.2"),
		net.ParseIP("169.254.169.253"),
		net.ParseIP("100.100.100.200"),
		net.ParseIP("fd00:ec2::254"),
	}
)

func normalizeURLForRequest(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return raw
	}
	// repair "https:// docs.example"
	if i := strings.Index(raw, "://"); i >= 0 {
		rest := raw[i+3:]
		raw = raw[:i+3] + strings.TrimLeft(rest, " \t")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	if sch := strings.ToLower(u.Scheme); sch != "http" && sch != "https" {
		return raw
	}
	return u.String()
}

func authorityAmbiguity(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil {
		return "invalid URL"
	}
	sch := strings.ToLower(u.Scheme)
	if sch != "http" && sch != "https" {
		return ""
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7F {
			return "control character in URL"
		}
	}
	if u.Host == "" {
		return "authority not introduced by //"
	}
	if strings.Contains(u.Host, `\`) || strings.Contains(raw, `\`+"@") {
		// backslash in authority: parse may have moved it; check netloc-like substring
	}
	// Reconstruct netloc from original after scheme://
	netloc := u.Host
	if u.User != nil {
		return "userinfo in authority"
	}
	// userinfo: look at raw authority
	if i := strings.Index(raw, "://"); i >= 0 {
		auth := raw[i+3:]
		if cut := strings.IndexAny(auth, "/?#"); cut >= 0 {
			auth = auth[:cut]
		}
		if strings.Contains(auth, `\`) {
			return "backslash in authority"
		}
		if strings.Contains(auth, "@") {
			return "userinfo in authority"
		}
		hostport := auth
		if strings.Contains(hostport, "%") {
			// percent-encoding in host (not port)
			h := hostport
			if j := strings.LastIndex(h, ":"); j >= 0 && !strings.Contains(h, "]") {
				h = h[:j]
			}
			h = strings.TrimPrefix(strings.TrimSuffix(h, "]"), "[")
			if strings.Contains(h, "%") {
				return "percent-encoding in host"
			}
		}
		if strings.ContainsFunc(hostport, unicode.IsSpace) {
			return "whitespace in host"
		}
	}
	_ = netloc
	return ""
}

func embeddedIPv4(ip net.IP) net.IP {
	if ip == nil {
		return nil
	}
	if v4 := ip.To4(); v4 != nil {
		return v4
	}
	return ip
}

func isAlwaysBlockedIP(ip net.IP) bool {
	ip = embeddedIPv4(ip)
	if ip == nil {
		return false
	}
	for _, b := range metadataIPs {
		if ip.Equal(b) {
			return true
		}
	}
	if ip4 := ip.To4(); ip4 != nil && linkLocalV4.Contains(ip4) {
		return true
	}
	return false
}

func isBlockedIP(ip net.IP) bool {
	ip = embeddedIPv4(ip)
	if ip == nil {
		return true
	}
	if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil && cgnatNet.Contains(ip4) {
		return true
	}
	// IPv4 reserved 240.0.0.0/4 (Python ip.is_reserved includes this)
	if ip4 := ip.To4(); ip4 != nil && ip4[0] >= 240 {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil && ip4[0] == 0 {
		return true
	}
	for _, n := range alwaysBlockedNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func urlHostname(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	host := u.Hostname()
	return strings.ToLower(strings.TrimSpace(host))
}

// isSafeURL reports whether url may be fetched. Fail-closed on parse/DNS errors.
// Literal and resolved private/internal/metadata addresses are blocked.
// This function does not perform any HTTP request.
func isSafeURL(raw string) bool {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	sch := strings.ToLower(u.Scheme)
	if sch != "http" && sch != "https" {
		return false
	}
	if authorityAmbiguity(raw) != "" {
		return false
	}
	host := urlHostname(raw)
	if host == "" {
		return false
	}
	if metadataHostnames[host] {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		if isAlwaysBlockedIP(ip) || isBlockedIP(ip) {
			return false
		}
		return true
	}
	// Hostname: resolve and check every answer; fail closed on DNS error.
	addrs, err := net.LookupIP(host)
	if err != nil {
		return false
	}
	if len(addrs) == 0 {
		return false
	}
	for _, ip := range addrs {
		if isAlwaysBlockedIP(ip) || isBlockedIP(ip) {
			return false
		}
	}
	return true
}

func isAlwaysBlockedURL(raw string) bool {
	host := urlHostname(raw)
	if host == "" {
		return false
	}
	if metadataHostnames[strings.ToLower(host)] {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	ip = embeddedIPv4(ip)
	for _, b := range metadataIPs {
		if ip.Equal(b) {
			return true
		}
	}
	return false
}

func urlCarriesSecret(raw string) bool {
	candidates := []string{raw}
	if u, err := url.QueryUnescape(raw); err == nil {
		candidates = append(candidates, u)
	}
	norm := normalizeURLForRequest(raw)
	candidates = append(candidates, norm)
	if u, err := url.QueryUnescape(norm); err == nil {
		candidates = append(candidates, u)
	}
	for _, c := range candidates {
		if prefixTokenRe.MatchString(c) || jwtRe.MatchString(c) {
			return true
		}
		// also catch unofficial-but-clear secret assignment in query
		low := strings.ToLower(c)
		if strings.Contains(low, "api_key=") || strings.Contains(low, "access_token=") {
			return true
		}
	}
	return false
}
