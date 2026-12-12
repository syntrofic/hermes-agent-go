package diagnostics

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

const userAgent = "hermes-agent/debug-share"
const pasteBase = "https://paste.rs/"
const dpasteBase = "https://dpaste.com/api/"
const defaultPortal = "https://portal.nousresearch.com"

type Client struct {
	Transport http.RoundTripper
	Now       func() time.Time
}

func (c Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func safeEndpoint(address string, local bool) bool {
	u, e := url.Parse(address)
	if e != nil || u.User != nil || u.Hostname() == "" || u.Fragment != "" {
		return false
	}
	if local && (net.ParseIP(u.Hostname()).IsLoopback() || u.Hostname() == "localhost") {
		return u.Scheme == "http" || u.Scheme == "https"
	}
	return u.Scheme == "https" && u.Hostname() != "localhost" && !net.ParseIP(u.Hostname()).IsLoopback()
}

func (c Client) request(method, address, typ string, body []byte) ([]byte, error) {
	req, e := http.NewRequest(method, address, bytes.NewReader(body))
	if e != nil {
		return nil, errors.New("invalid request")
	}
	req.Header.Set("User-Agent", userAgent)
	if typ != "" {
		req.Header.Set("Content-Type", typ)
	}
	if typ == "application/json" {
		req.Header.Set("Accept", "application/json")
	}
	timeout := 30 * time.Second
	if method == "PUT" {
		timeout = 120 * time.Second
	}
	client := http.Client{Transport: c.Transport, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, e := client.Do(req)
	if e != nil {
		return nil, errors.New("connection failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	data, e := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if e != nil || len(data) > 65536 {
		return nil, errors.New("invalid response")
	}
	return data, nil
}

var pastePattern = regexp.MustCompile(`^https?://paste\.rs/([a-zA-Z0-9_-]+)/*$`)
var dpastePattern = regexp.MustCompile(`^https?://dpaste\.com/[a-zA-Z0-9_-]+/?$`)

func pasteID(address string) string {
	match := pastePattern.FindStringSubmatch(strings.TrimSpace(address))
	if match == nil {
		return ""
	}
	return match[1]
}
func IsDpaste(address string) bool { return dpastePattern.MatchString(strings.TrimSpace(address)) }
func (c Client) Delete(address string) error {
	id := pasteID(address)
	if id == "" {
		return errors.New("invalid paste URL")
	}
	_, e := c.request("DELETE", pasteBase+id, "", nil)
	return e
}

// SharePublic only accepts a line budget, never a string from a caller.
// Full logs and raw config can only enter the separate private path.
func (c Client) SharePublic(lines, days int) (address string, scheduled bool, err error) {
	report := PublicSummary(lines)
	data, e := c.request("POST", pasteBase, "text/plain; charset=utf-8", []byte(report))
	if e == nil {
		if u := strings.TrimSpace(string(data)); pasteID(u) != "" {
			return u, c.schedule(u) == nil, nil
		}
		e = errors.New("unexpected response")
	}
	const boundary = "----HermesDebugBoundary9f3c"
	var form bytes.Buffer
	for _, pair := range [][2]string{{"content", report}, {"syntax", "text"}, {"expiry_days", fmt.Sprint(max(days, 1))}} {
		fmt.Fprintf(&form, "--%s\r\nContent-Disposition: form-data; name=\"%s\"\r\n\r\n%s\r\n", boundary, pair[0], pair[1])
	}
	fmt.Fprintf(&form, "--%s--\r\n", boundary)
	data, other := c.request("POST", dpasteBase, "multipart/form-data; boundary="+boundary, form.Bytes())
	if other == nil {
		if u := strings.TrimSpace(string(data)); IsDpaste(u) {
			return u, false, nil
		}
		other = errors.New("unexpected response")
	}
	return "", false, fmt.Errorf("Failed to upload to any paste service:\n  paste.rs: %v\n  dpaste.com: %v", e, other)
}

type UploadResult struct{ ViewURL, Expires, ID string }

func (c Client) SharePrivate(bundle Bundle, redacted bool) (UploadResult, error) {
	var result UploadResult
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("HERMES_DIAGNOSTICS_BASE_URL")), "/")
	if base == "" {
		base = defaultPortal
	}
	if !safeEndpoint(base, true) {
		return result, errors.New("invalid diagnostics endpoint")
	}
	data, e := bundle.Encode(c.now(), redacted)
	if e != nil {
		return result, errors.New("could not encode diagnostics")
	}
	payload, _ := json.Marshal(map[string]any{"contentType": "application/gzip", "sizeBytes": len(data)})
	raw, e := c.request("POST", base+"/api/diagnostics/upload-url", "application/json", payload)
	if e != nil {
		return result, fmt.Errorf("diagnostics upload-url request: %w", e)
	}
	var reply struct {
		UploadURL   string `json:"uploadUrl"`
		ViewURL     string `json:"viewUrl"`
		OtherURL    string `json:"view_url"`
		Expires     string `json:"expiresAt"`
		OtherExpiry string `json:"expires_at"`
		ID          string `json:"id"`
	}
	if json.Unmarshal(raw, &reply) != nil {
		return result, errors.New("diagnostics upload-url returned invalid JSON")
	}
	u, _ := url.Parse(base)
	local := net.ParseIP(u.Hostname()).IsLoopback() || u.Hostname() == "localhost"
	if !safeEndpoint(reply.UploadURL, local) {
		return result, errors.New("diagnostics upload-url response missing a valid 'uploadUrl'")
	}
	if local {
		put, _ := url.Parse(reply.UploadURL)
		if put.Host != u.Host {
			return result, errors.New("unexpected diagnostics destination")
		}
	}
	if _, e := c.request("PUT", reply.UploadURL, "application/gzip", data); e != nil {
		return result, fmt.Errorf("diagnostics bundle PUT: %w", e)
	}
	// Only the viewer URL is returned. Never log an upload URL or signature.
	if address := or(reply.ViewURL, reply.OtherURL); safeEndpoint(address, local) {
		v, _ := url.Parse(address)
		if v.RawQuery == "" {
			result.ViewURL = address
		}
	}
	if expiry := or(reply.Expires, reply.OtherExpiry); expiry != "" {
		if _, e := time.Parse(time.RFC3339, expiry); e == nil {
			result.Expires = expiry
		}
	}
	if regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`).MatchString(reply.ID) {
		result.ID = reply.ID
	} else {
		result.ID = "?"
	}
	return result, nil
}
