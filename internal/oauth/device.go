package oauth

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// DeviceCodeGrantType is official DEVICE_CODE_GRANT_TYPE (RFC 8628).
const DeviceCodeGrantType = "urn:ietf:params:oauth:grant-type:device_code"

// DeviceAuthPollIntervalCap is official DEVICE_AUTH_POLL_INTERVAL_CAP_SECONDS (Nous caps at 1s).
const DeviceAuthPollIntervalCap = 1

// ErrDeviceFlowCancelled is official DeviceFlowCancelled.
var ErrDeviceFlowCancelled = errors.New("device flow cancelled")

// AuthError is official AuthError: a structured auth error with UX mapping hints.
type AuthError struct {
	Message         string
	Provider        string
	Code            string
	ReloginRequired bool
	RetryAfter      *float64
	Retryable       *bool
}

func (e *AuthError) Error() string { return e.Message }

// NewAuthError builds an AuthError.
func NewAuthError(message, provider, code string, relogin bool) *AuthError {
	return &AuthError{Message: message, Provider: provider, Code: code, ReloginRequired: relogin}
}

// DevicePollOptions are the knobs for PollDeviceToken.
type DevicePollOptions struct {
	ExpiresIn    int
	PollInterval int
	// Post issues one token-endpoint request. The poller owns the schedule.
	Post func() (*http.Response, error)
	// ValidateSuccess runs on a 200 JSON body; a non-nil error aborts the poll.
	ValidateSuccess func(map[string]any) error
	// OnNonJSONError builds the exception for a non-JSON, non-edge error body.
	OnNonJSONError func(*http.Response) error
	// OnError builds the exception for a JSON OAuth error (after pending/slow_down).
	OnError func(*http.Response, map[string]any) error
	// OnTimeout builds the exception when the device code expires.
	OnTimeout func() error
	// Cancelled, when non-nil and true, ends the poll with ErrDeviceFlowCancelled.
	Cancelled func() bool
	// Clock overrides time for tests (default: real wall clock).
	Clock DeviceClock
}

// DeviceClock is the monotonic clock and sleeper the poll loop uses.
type DeviceClock interface {
	Monotonic() float64
	Sleep(seconds float64)
}

type realClock struct{}

func (realClock) Monotonic() float64 { return float64(time.Now().UnixNano()) / 1e9 }
func (realClock) Sleep(s float64) {
	if s > 0 {
		time.Sleep(time.Duration(s * float64(time.Second)))
	}
}

// FakeClock is a test clock: Sleep advances Monotonic without a wall wait.
type FakeClock struct {
	T      float64
	Sleeps []float64
}

func (c *FakeClock) Monotonic() float64 { return c.T }
func (c *FakeClock) Sleep(s float64) {
	c.Sleeps = append(c.Sleeps, round6(s))
	c.T += s
}

func round6(s float64) float64 { return math.Round(s*1e6) / 1e6 }

// PollDeviceToken is official _poll_device_token_generic (RFC 8628): authorization_pending
// sleeps and retries; slow_down grows the interval by 1s (cap 30); a non-JSON 408/429/5xx
// or a 403 with x-vercel-mitigated backs off (Retry-After, capped at 60s and the deadline);
// every other error, a non-JSON error body, and the deadline become the caller's exceptions.
func PollDeviceToken(opt DevicePollOptions) (map[string]any, error) {
	clock := opt.Clock
	if clock == nil {
		clock = realClock{}
	}
	deadline := clock.Monotonic() + math.Max(1, float64(opt.ExpiresIn))
	currentInterval := float64(opt.PollInterval)
	edgeBackoff := 0.0
	unavailable := 0
	cancellableSleep := func(seconds float64) error {
		if opt.Cancelled == nil {
			clock.Sleep(seconds)
			return nil
		}
		wake := clock.Monotonic() + seconds
		for !opt.Cancelled() {
			remaining := wake - clock.Monotonic()
			if remaining <= 0 {
				return nil
			}
			clock.Sleep(math.Min(1.0, remaining))
		}
		return ErrDeviceFlowCancelled
	}
	for clock.Monotonic() < deadline {
		if opt.Cancelled != nil && opt.Cancelled() {
			return nil, ErrDeviceFlowCancelled
		}
		resp, err := opt.Post()
		if err != nil {
			return nil, err
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == 200 {
			var payload map[string]any
			if err := json.Unmarshal(body, &payload); err != nil {
				return nil, err
			}
			if opt.ValidateSuccess != nil {
				if err := opt.ValidateSuccess(payload); err != nil {
					return nil, err
				}
			}
			return payload, nil
		}
		var errorPayload map[string]any
		if err := json.Unmarshal(body, &errorPayload); err != nil {
			status := resp.StatusCode
			if status == 408 || status == 429 || status >= 500 ||
				(status == 403 && resp.Header.Get("x-vercel-mitigated") != "") {
				unavailable = status
				if ra, ok := ParseRetryAfterSeconds(resp.Header); ok {
					edgeBackoff = math.Min(math.Max(currentInterval, ra), 60)
				} else {
					edgeBackoff = math.Min(math.Max(math.Max(edgeBackoff*2, currentInterval*2), 5), 60)
				}
				wait := math.Max(0, math.Min(edgeBackoff, deadline-clock.Monotonic()))
				if err := cancellableSleep(wait); err != nil {
					return nil, err
				}
				continue
			}
			// Official calls response.raise_for_status() (any non-2xx, including redirects)
			// then on_non_json_error (unreachable when raise_for_status always fires first).
			if status < 200 || status >= 300 {
				url := ""
				if resp.Request != nil {
					url = resp.Request.URL.String()
				}
				return nil, &HTTPStatusError{StatusCode: status, Method: "POST", URL: url}
			}
			if opt.OnNonJSONError != nil {
				return nil, opt.OnNonJSONError(resp)
			}
			return nil, fmt.Errorf("token endpoint non-JSON error: HTTP %d", status)
		}
		edgeBackoff, unavailable = 0, 0
		errorCode, _ := errorPayload["error"].(string)
		switch errorCode {
		case "authorization_pending":
			wait := math.Min(currentInterval, math.Max(0, deadline-clock.Monotonic()))
			if err := cancellableSleep(wait); err != nil {
				return nil, err
			}
			continue
		case "slow_down":
			currentInterval = math.Min(currentInterval+1, 30)
			if err := cancellableSleep(currentInterval); err != nil {
				return nil, err
			}
			continue
		}
		if opt.OnError != nil {
			return nil, opt.OnError(resp, errorPayload)
		}
		return nil, fmt.Errorf("oauth error %v", errorPayload["error"])
	}
	var timeout error
	if opt.OnTimeout != nil {
		timeout = opt.OnTimeout()
	} else {
		timeout = errors.New("device code expired")
	}
	if unavailable != 0 {
		return nil, &TimeoutWithCause{Err: timeout, Cause: &ConnectionError{fmt.Sprintf("token endpoint answered HTTP %d", unavailable)}}
	}
	return nil, timeout
}

// TimeoutWithCause is "raise on_timeout() from ConnectionError(...)" for the outage path.
type TimeoutWithCause struct {
	Err, Cause error
}

func (e *TimeoutWithCause) Error() string      { return e.Err.Error() }
func (e *TimeoutWithCause) Unwrap() error      { return e.Err }
func (e *TimeoutWithCause) UnwrapCause() error { return e.Cause }

// ConnectionError mirrors a Python ConnectionError used as __cause__ on timeout-during-outage.
type ConnectionError struct{ Msg string }

func (e *ConnectionError) Error() string { return e.Msg }

// HTTPStatusError mirrors httpx.HTTPStatusError.raise_for_status for the recorded cases.
type HTTPStatusError struct {
	StatusCode int
	Method     string
	URL        string
}

func (e *HTTPStatusError) Error() string {
	kind := "Client error"
	if e.StatusCode >= 500 {
		kind = "Server error"
	} else if e.StatusCode >= 300 && e.StatusCode < 400 {
		kind = "Redirect response"
	}
	phrase := http.StatusText(e.StatusCode)
	if phrase == "" {
		phrase = "Unknown"
	}
	label := fmt.Sprintf("%d %s", e.StatusCode, phrase)
	if e.StatusCode >= 300 && e.StatusCode < 400 {
		// httpx: "Redirect response '302 Found' for url '...'"
		return fmt.Sprintf("%s '%s' for url '%s'\nFor more information check: https://developer.mozilla.org/en-US/docs/Web/HTTP/Status/%d",
			kind, label, e.URL, e.StatusCode)
	}
	return fmt.Sprintf("%s '%s' for url '%s'\nFor more information check: https://developer.mozilla.org/en-US/docs/Web/HTTP/Status/%d",
		kind, label, e.URL, e.StatusCode)
}

// ParseRetryAfterSeconds is official agent.retry_utils.parse_retry_after_seconds: a numeric
// Retry-After or HTTP-date, clamped at 0; ok=false when absent / unparseable. Bools are refused.
func ParseRetryAfterSeconds(h http.Header) (float64, bool) {
	raw := h.Get("Retry-After")
	if raw == "" {
		raw = h.Get("retry-after")
	}
	if raw == "" {
		return 0, false
	}
	text := strings.TrimSpace(raw)
	if text == "" {
		return 0, false
	}
	if f, err := strconv.ParseFloat(text, 64); err == nil {
		return math.Max(0, f), true
	}
	when, err := http.ParseTime(text)
	if err != nil {
		return 0, false
	}
	return math.Max(0, time.Until(when).Seconds()), true
}

// PKCECodeVerifier is official _pkce_code_verifier (urlsafe b64 of length random bytes, ≤128).
func PKCECodeVerifier(length int) string {
	if length <= 0 {
		length = 64
	}
	b := make([]byte, length)
	if _, err := io.ReadFull(randReader(), b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)[:min(128, base64.RawURLEncoding.EncodedLen(length))]
}

// PKCECodeChallenge is official _pkce_code_challenge (S256).
func PKCECodeChallenge(verifier string) string {
	sum := sha256Sum([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// DecodeJWTClaims is official _decode_jwt_claims: payload of a 3-part JWT, or {}.
func DecodeJWTClaims(token string) map[string]any {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return map[string]any{}
	}
	payload := parts[1]
	if m := len(payload) % 4; m != 0 {
		payload += strings.Repeat("=", 4-m)
	}
	raw, err := base64.URLEncoding.DecodeString(payload)
	if err != nil {
		return map[string]any{}
	}
	var claims map[string]any
	if json.Unmarshal(raw, &claims) != nil || claims == nil {
		return map[string]any{}
	}
	return claims
}

// UTCNowZ is official _utc_now_z: now(UTC).isoformat() with +00:00 → Z.
func UTCNowZ(now time.Time) string {
	return strings.Replace(PyISOFormatUTC(now), "+00:00", "Z", 1)
}

// ParseISOTimestamp is official _parse_iso_timestamp: Z→+00:00, naive→UTC, epoch seconds.
func ParseISOTimestamp(value any) (float64, bool) {
	text, ok := value.(string)
	if !ok {
		return 0, false
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, false
	}
	if strings.HasSuffix(text, "Z") {
		text = text[:len(text)-1] + "+00:00"
	}
	t, ok := PyFromISOFormat(text)
	if !ok {
		return 0, false
	}
	if t.Location() == time.Local {
		// Official: naive → UTC.
		t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.UTC)
	}
	return float64(t.UnixNano()) / 1e9, true
}

// IsExpiring is official _is_expiring.
func IsExpiring(expiresAtISO any, skewSeconds int) bool {
	epoch, ok := ParseISOTimestamp(expiresAtISO)
	return !ok || epoch <= float64(time.Now().Unix())+float64(skewSeconds)
}

// helpers used from device.go without importing crypto in the poll file twice
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
