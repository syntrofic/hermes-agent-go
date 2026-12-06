// Package httpx is the one HTTP client surface for Hermes network features: configurable base
// URL and timeouts, proxy environment (HTTP(S)_PROXY / ALL_PROXY / NO_PROXY like Python httpx
// trust_env), the official redirect credential boundary and wire-body caps (tools/mcp/errors.py),
// and an SSE event reader. Tests point BaseURL at httpxtest loopback servers.
package httpx

import (
	"context"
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

// DefaultMaxBodyBytes is the official MCP wire-body cap (_MCP_HTTP_MAX_BODY_BYTES, 10 MiB).
const DefaultMaxBodyBytes = 10 * 1024 * 1024

// Options configures a Client. Zero values mean: no base URL, 30 s overall timeout, 10 s
// connect timeout, proxies from the environment, Authorization stripped on cross-origin
// redirects, no body cap.
type Options struct {
	BaseURL        string
	Timeout        time.Duration // whole request incl. body; 0 = 30 s, <0 = none (streams)
	ConnectTimeout time.Duration
	Headers        map[string]string // sent on every request unless the request sets them
	UserAgent      string
	// MaxBodyBytes caps every response body: a larger Content-Length fails up front, finite
	// bodies fail once they exceed it, SSE bodies are capped per event. 0 = no cap.
	MaxBodyBytes int64
	// CapLabel prefixes cap errors ("MCP" gives the official "MCP HTTP response exceeds …").
	CapLabel string
	// StrictRedirectHeaders also strips every name in Headers on cross-origin redirects
	// (Agent Plugins v1 strict_redirect_headers); Authorization is always stripped.
	StrictRedirectHeaders bool
	MaxRedirects          int // 0 = 20 (httpx default)
	NoProxyEnv            bool
	// Getenv reads proxy variables (default os.Getenv).
	Getenv func(string) string
	// RedactURL renders URLs in error text (default: userinfo password masked).
	RedactURL func(string) string
	Transport http.RoundTripper // base transport override (tests)
}

// Client wraps net/http with Options.
type Client struct {
	opts Options
	base *url.URL
	HTTP *http.Client
}

// New builds a Client.
func New(o Options) (*Client, error) {
	c := &Client{opts: o}
	if o.BaseURL != "" {
		u, err := url.Parse(o.BaseURL)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return nil, fmt.Errorf("httpx: invalid base URL %q", c.shown(o.BaseURL))
		}
		c.base = u
	}
	if c.opts.Getenv == nil {
		c.opts.Getenv = os.Getenv
	}
	if c.opts.RedactURL == nil {
		c.opts.RedactURL = MaskURLPassword
	}
	ct := o.ConnectTimeout
	if ct <= 0 {
		ct = 10 * time.Second
	}
	rt := o.Transport
	if rt == nil {
		tr := &http.Transport{
			DialContext:           (&net.Dialer{Timeout: ct, KeepAlive: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:   ct,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          100,
			IdleConnTimeout:       90 * time.Second,
			ExpectContinueTimeout: time.Second,
		}
		if !o.NoProxyEnv {
			tr.Proxy = c.proxyFunc()
		}
		rt = tr
	}
	if o.MaxBodyBytes > 0 {
		rt = &capTransport{inner: rt, limit: o.MaxBodyBytes, label: o.CapLabel, shown: c.shown}
	}
	timeout := o.Timeout
	switch {
	case timeout == 0:
		timeout = 30 * time.Second
	case timeout < 0:
		timeout = 0
	}
	maxRedirects := o.MaxRedirects
	if maxRedirects <= 0 {
		maxRedirects = 20
	}
	c.HTTP = &http.Client{Transport: rt, Timeout: timeout, CheckRedirect: c.checkRedirect(maxRedirects)}
	return c, nil
}

func (c *Client) shown(u string) string {
	if c.opts.RedactURL == nil {
		return MaskURLPassword(u)
	}
	return c.opts.RedactURL(u)
}

// MaskURLPassword hides a userinfo password in u.
func MaskURLPassword(u string) string {
	p, err := url.Parse(u)
	if err != nil || p.User == nil {
		return u
	}
	if _, has := p.User.Password(); has {
		p.User = url.UserPassword(p.User.Username(), "***")
	}
	return p.String()
}

func origin(u *url.URL) string {
	port := u.Port()
	if port == "" {
		switch u.Scheme {
		case "http":
			port = "80"
		case "https":
			port = "443"
		}
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Hostname()) + ":" + port
}

// checkRedirect enforces the official redirect credential boundary: a follow-up to another
// origin (scheme, host, port) loses Authorization, and with StrictRedirectHeaders every
// configured header too.
func (c *Client) checkRedirect(max int) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= max {
			return fmt.Errorf("httpx: stopped after %d redirects", max)
		}
		if origin(req.URL) != origin(via[0].URL) {
			req.Header.Del("Authorization")
			if c.opts.StrictRedirectHeaders {
				for k := range c.opts.Headers {
					req.Header.Del(k)
				}
			}
		}
		return nil
	}
}

// proxyFunc mirrors httpx trust_env: scheme proxies, ALL_PROXY fallback, NO_PROXY bypass
// (comma list of hosts / .domains / *, ports allowed), loopback never proxied by default.
func (c *Client) proxyFunc() func(*http.Request) (*url.URL, error) {
	return func(r *http.Request) (*url.URL, error) {
		get := func(names ...string) string {
			for _, n := range names {
				if v := strings.TrimSpace(c.opts.Getenv(n)); v != "" {
					return v
				}
			}
			return ""
		}
		host := strings.ToLower(r.URL.Hostname())
		if noProxyMatch(host, r.URL.Port(), get("NO_PROXY", "no_proxy")) {
			return nil, nil
		}
		var p string
		if r.URL.Scheme == "https" {
			p = get("HTTPS_PROXY", "https_proxy")
		} else {
			p = get("HTTP_PROXY", "http_proxy")
		}
		if p == "" {
			p = get("ALL_PROXY", "all_proxy")
		}
		if p == "" {
			return nil, nil
		}
		if !strings.Contains(p, "://") {
			p = "http://" + p
		}
		return url.Parse(p)
	}
}

func noProxyMatch(host, port, list string) bool {
	if list == "" {
		return false
	}
	for _, e := range strings.Split(list, ",") {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == "" {
			continue
		}
		if e == "*" {
			return true
		}
		if h, p, err := net.SplitHostPort(e); err == nil {
			if p != port {
				continue
			}
			e = h
		}
		e = strings.TrimPrefix(e, "*")
		if strings.HasPrefix(e, ".") {
			if strings.HasSuffix(host, e) || host == e[1:] {
				return true
			}
			continue
		}
		if host == e || strings.HasSuffix(host, "."+e) {
			return true
		}
		if _, cidr, err := net.ParseCIDR(e); err == nil {
			if ip := net.ParseIP(host); ip != nil && cidr.Contains(ip) {
				return true
			}
		}
	}
	return false
}

// URL resolves ref against BaseURL (absolute refs are returned as-is).
func (c *Client) URL(ref string) (string, error) {
	u, err := url.Parse(ref)
	if err != nil {
		return "", err
	}
	if u.IsAbs() || c.base == nil {
		return u.String(), nil
	}
	b := *c.base
	if !strings.HasSuffix(b.Path, "/") && !strings.HasPrefix(ref, "/") {
		b.Path += "/"
	}
	return b.ResolveReference(u).String(), nil
}

// NewRequest builds a request against BaseURL with the default headers applied.
func (c *Client) NewRequest(ctx context.Context, method, ref string, body io.Reader) (*http.Request, error) {
	full, err := c.URL(ref)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, full, body)
	if err != nil {
		return nil, err
	}
	for k, v := range c.opts.Headers {
		req.Header.Set(k, v)
	}
	if c.opts.UserAgent != "" {
		req.Header.Set("User-Agent", c.opts.UserAgent)
	}
	return req, nil
}

// Do sends req.
func (c *Client) Do(req *http.Request) (*http.Response, error) { return c.HTTP.Do(req) }

// ErrBodyTooLarge is returned (wrapped) when a response breaks MaxBodyBytes.
var ErrBodyTooLarge = errors.New("httpx: body exceeds cap")

// CapError carries the official cap wording.
type CapError struct{ Msg string }

func (e *CapError) Error() string { return e.Msg }
func (e *CapError) Unwrap() error { return ErrBodyTooLarge }
func capPrefix(label string) string {
	if label == "" {
		return ""
	}
	return label + " "
}
