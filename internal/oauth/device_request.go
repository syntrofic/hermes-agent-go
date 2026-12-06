package oauth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DeviceCode is the RFC 8628 device-authorization response subset.
type DeviceCode struct {
	DeviceCode              string
	UserCode                string
	VerificationURI         string
	VerificationURIComplete string
	ExpiresIn               int
	Interval                int
	Raw                     map[string]any
}

// RequestDeviceCodeOpts configures RequestDeviceCode.
type RequestDeviceCodeOpts struct {
	URL      string
	ClientID string
	Scope    string
	Timeout  time.Duration
	HTTP     *http.Client
	Extra    url.Values
}

// RequestDeviceCode POSTs form-urlencoded client_id[+scope] to the device-code endpoint.
func RequestDeviceCode(ctx context.Context, opt RequestDeviceCodeOpts) (DeviceCode, error) {
	var zero DeviceCode
	if strings.TrimSpace(opt.URL) == "" || strings.TrimSpace(opt.ClientID) == "" {
		return zero, fmt.Errorf("device code URL and client_id are required")
	}
	form := url.Values{}
	form.Set("client_id", strings.TrimSpace(opt.ClientID))
	if s := strings.TrimSpace(opt.Scope); s != "" {
		form.Set("scope", s)
	}
	for k, vs := range opt.Extra {
		for _, v := range vs {
			form.Set(k, v)
		}
	}
	timeout := opt.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, opt.URL, strings.NewReader(form.Encode()))
	if err != nil {
		return zero, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	client := opt.HTTP
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return zero, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return zero, err
	}
	if resp.StatusCode != 200 {
		return zero, fmt.Errorf("device-code request failed (HTTP %d)", resp.StatusCode)
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return zero, fmt.Errorf("device-code response invalid JSON: %w", err)
	}
	dc := DeviceCode{Raw: raw}
	dc.DeviceCode, _ = raw["device_code"].(string)
	dc.UserCode, _ = raw["user_code"].(string)
	dc.VerificationURI, _ = raw["verification_uri"].(string)
	dc.VerificationURIComplete, _ = raw["verification_uri_complete"].(string)
	dc.ExpiresIn = intField(raw["expires_in"], 0)
	dc.Interval = intField(raw["interval"], 5)
	missing := []string{}
	for _, f := range []struct {
		name, val string
	}{
		{"device_code", dc.DeviceCode},
		{"user_code", dc.UserCode},
		{"verification_uri", dc.VerificationURI},
	} {
		if strings.TrimSpace(f.val) == "" {
			missing = append(missing, f.name)
		}
	}
	if dc.ExpiresIn <= 0 {
		missing = append(missing, "expires_in")
	}
	if len(missing) > 0 {
		return zero, fmt.Errorf("device-code response missing fields: %s", strings.Join(missing, ", "))
	}
	if dc.Interval < 1 {
		dc.Interval = 5
	}
	return dc, nil
}

func intField(v any, def int) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case int64:
		return int(x)
	case json.Number:
		n, err := x.Int64()
		if err != nil {
			return def
		}
		return int(n)
	default:
		return def
	}
}

// FormatDeviceInstructions is official _print_device_code_instructions body (no browser open).
func FormatDeviceInstructions(verificationURL, userCode string) string {
	var b strings.Builder
	b.WriteString("\nTo continue:\n")
	b.WriteString("  1. Open: " + verificationURL + "\n")
	b.WriteString("  2. If prompted, enter code: " + userCode + "\n")
	return b.String()
}

// VerificationURL prefers verification_uri_complete when set.
func (d DeviceCode) VerificationURL() string {
	if strings.TrimSpace(d.VerificationURIComplete) != "" {
		return d.VerificationURIComplete
	}
	return d.VerificationURI
}
