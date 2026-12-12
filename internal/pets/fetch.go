package pets

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// HTTP for petdex (manifest, spritesheet, pet.json) with the official SSRF floor
// (utils/url_safety.is_safe_url + create_ssrf_safe_client's connect-time guard). Kept local to
// the pets package until lane 01's internal/httpx lands; see docs/lanes/05.md D-05-002.

const userAgent = "hermes-agent-petdex"

// Network is the resolver/dialer the fetcher uses. Tests point it at a 127.0.0.1 mock.
type Network struct {
	LookupIP func(ctx context.Context, host string) ([]net.IP, error)
	Dial     func(ctx context.Context, network, addr string) (net.Conn, error)
	RootCAs  *x509.CertPool // nil = system roots
}

func defaultNetwork() Network {
	d := &net.Dialer{Timeout: 30 * time.Second}
	return Network{
		LookupIP: func(ctx context.Context, host string) ([]net.IP, error) {
			return net.DefaultResolver.LookupIP(ctx, "ip", host)
		},
		Dial: d.DialContext,
	}
}

// Net is the active network; tests swap it.
var Net = defaultNetwork()

var blockedHostnames = map[string]bool{"metadata.google.internal": true, "metadata.goog": true}

func cidrs(list ...string) []*net.IPNet {
	out := make([]*net.IPNet, len(list))
	for i, s := range list {
		_, n, err := net.ParseCIDR(s)
		if err != nil {
			panic(err)
		}
		out[i] = n
	}
	return out
}

// Python ipaddress is_private/is_reserved/is_link_local/... tables plus url_safety's extra
// CGNAT, metadata and IPv6 special-use networks.
var blockedNets = cidrs(
	// IPv4: ipaddress is_private (3.14) ∪ is_loopback ∪ is_link_local ∪ is_multicast ∪ is_reserved
	// ∪ is_unspecified, then url_safety's CGNAT and metadata floor.
	"0.0.0.0/8", "10.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/29",
	"192.0.0.170/31", "192.0.2.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24",
	"203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4", "255.255.255.255/32", "100.64.0.0/10",
	"100.100.100.200/32",
	// IPv6: is_private ∪ is_link_local ∪ is_multicast ∪ is_site_local, url_safety special use and
	// metadata; is_reserved (everything outside 2000::/3 not listed here) is checked in blockedIP.
	"::1/128", "::/128", "64:ff9b:1::/48", "100::/64", "2001::/23", "2001:db8::/32", "2001:10::/28",
	"2001:2::/48", "2001:20::/28", "fc00::/7", "fe80::/10", "fec0::/10", "ff00::/8", "fd00:ec2::254/128",
)

var globalUnicast6 = cidrs("2000::/3")[0]

// embeddedIPv4 classifies IPv4-mapped (::ffff:a.b.c.d) and translated (::ffff:0:a.b.c.d) forms by
// the embedded IPv4 address, like url_safety._embedded_ipv4.
func embeddedIPv4(ip net.IP) net.IP {
	if v4 := ip.To4(); v4 != nil {
		return v4
	}
	if len(ip) == net.IPv6len {
		pre := []byte{0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff, 0, 0}
		if string(ip[:12]) == string(pre) {
			return net.IP(ip[12:16])
		}
	}
	return ip
}

func blockedIP(ip net.IP) bool {
	ip = embeddedIPv4(ip)
	if ip.To4() == nil && !globalUnicast6.Contains(ip) {
		return true // ipaddress IPv6 is_reserved / private / link-local / multicast
	}
	for _, n := range blockedNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func proxyConfigured() bool {
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
		if os.Getenv(k) != "" {
			return true
		}
	}
	return false
}

// isSafeURL is url_safety.is_safe_url with allow_private_urls off.
func isSafeURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if s := strings.ToLower(u.Scheme); s != "http" && s != "https" {
		return false
	}
	if u.User != nil || u.Host == "" || strings.ContainsAny(raw, "\\") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || blockedHostnames[host] {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return !blockedIP(ip)
	}
	ips, err := Net.LookupIP(context.Background(), host)
	if err != nil {
		return proxyConfigured()
	}
	if len(ips) == 0 {
		return false
	}
	for _, ip := range ips {
		if blockedIP(ip) {
			return false
		}
	}
	return true
}

// guardedDial resolves addr and refuses private/internal answers at connect time, so redirect hops
// are covered too (create_ssrf_safe_client).
func guardedDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if blockedHostnames[strings.ToLower(host)] {
		return nil, fmt.Errorf("Blocked request to internal hostname: %s", host)
	}
	var ips []net.IP
	if ip := net.ParseIP(host); ip != nil {
		ips = []net.IP{ip}
	} else if ips, err = Net.LookupIP(ctx, host); err != nil {
		return nil, fmt.Errorf("[Errno -2] Name or service not known")
	}
	var lastErr error = fmt.Errorf("[Errno -2] Name or service not known")
	for _, ip := range ips {
		if blockedIP(ip) {
			return nil, fmt.Errorf("Blocked request to private/internal address: %s", host)
		}
	}
	for _, ip := range ips {
		c, err := Net.Dial(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return c, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func newClient(timeoutSec float64) *http.Client {
	tr := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         guardedDial,
		TLSClientConfig:     &tls.Config{RootCAs: Net.RootCAs},
		TLSHandshakeTimeout: time.Duration(timeoutSec * float64(time.Second)),
	}
	return &http.Client{
		Transport: tr,
		Timeout:   time.Duration(timeoutSec * float64(time.Second)),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 20 {
				return errors.New("Exceeded maximum allowed redirects.")
			}
			return nil
		},
	}
}

// statusError is httpx Response.raise_for_status's message.
func statusError(resp *http.Response) error {
	code := resp.StatusCode
	kind := map[int]string{1: "Informational response", 3: "Redirect response", 4: "Client error", 5: "Server error"}[code/100]
	if kind == "" {
		kind = "Invalid status code"
	}
	msg := fmt.Sprintf("%s '%d %s' for url '%s'", kind, code, http.StatusText(code), resp.Request.URL.String())
	if loc := resp.Header.Get("Location"); code/100 == 3 && loc != "" {
		msg += fmt.Sprintf("\nRedirect location: '%s'", loc)
	}
	return fmt.Errorf("%s\nFor more information check: https://developer.mozilla.org/en-US/docs/Web/HTTP/Status/%d", msg, code)
}

func cleanErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Err != nil {
		var se *os.SyscallError
		if errors.As(op.Err, &se) {
			return fmt.Errorf("[Errno %d] %s", errnoOf(se), capitalize(se.Err.Error()))
		}
		return op.Err
	}
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "Client.Timeout") {
		return errors.New("timed out")
	}
	return err
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// fetch performs a GET (SSRF-checked first) and returns the response with a successful status.
func fetch(raw string, timeoutSec float64) (*http.Response, error) {
	if !isSafeURL(raw) {
		return nil, fmt.Errorf("Pet store URL failed the SSRF safety check: %s", raw)
	}
	req, err := http.NewRequest("GET", raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := newClient(timeoutSec).Do(req)
	if err != nil {
		return nil, cleanErr(err)
	}
	if resp.StatusCode/100 != 2 {
		resp.Body.Close()
		return nil, statusError(resp)
	}
	return resp, nil
}

// httpGet is store._http_get + .content.
func httpGet(raw string, timeoutSec float64) ([]byte, error) {
	resp, err := fetch(raw, timeoutSec)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, cleanErr(err)
	}
	return b, nil
}

// download is store._download: stream to dest via a .part temp file.
func download(raw, dest string, timeoutSec float64) error {
	resp, err := fetch(raw, timeoutSec)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	tmp := dest + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		return cleanErr(err)
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dest)
}

func isPetdexHost(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "petdex.dev" || strings.HasSuffix(h, ".petdex.dev")
}
