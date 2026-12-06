package oauth

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

// TestDevicePollMatchesOfficial replays testdata/golden/oracle/oauth_device_poll.json, recorded
// from hermes_cli.auth_device_flow._poll_device_token_generic with a fake clock
// (scripts/oracle_oauth_device_poll.py). Sleep schedule, post count and outcome must match.
func TestDevicePollMatchesOfficial(t *testing.T) {
	b, err := os.ReadFile("../../testdata/golden/oracle/oauth_device_poll.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name     string `json:"name"`
		Expires  int    `json:"expires_in"`
		Interval int    `json:"interval"`
		Script   []struct {
			Status  int               `json:"status"`
			Headers map[string]string `json:"headers"`
			Body    string            `json:"body"`
		} `json:"script"`
		Posts   int            `json:"posts"`
		Sleeps  []float64      `json:"sleeps"`
		Payload map[string]any `json:"payload"`
		Error   string         `json:"error"`
		Message string         `json:"message"`
		Cause   *string        `json:"cause"`
	}
	if err := json.Unmarshal(b, &cases); err != nil || len(cases) < 10 {
		t.Fatal(err, len(cases))
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			clock := &FakeClock{T: 1000}
			posts := 0
			opt := DevicePollOptions{
				ExpiresIn: c.Expires, PollInterval: c.Interval, Clock: clock,
				Post: func() (*http.Response, error) {
					i := posts
					if i >= len(c.Script) {
						i = len(c.Script) - 1
					}
					posts++
					s := c.Script[i]
					h := http.Header{}
					for k, v := range s.Headers {
						h.Set(k, v)
					}
					req, _ := http.NewRequest("POST", "http://auth.test/token", nil)
					return &http.Response{StatusCode: s.Status, Header: h, Body: io.NopCloser(strings.NewReader(s.Body)), Request: req}, nil
				},
				ValidateSuccess: func(p map[string]any) error {
					if _, ok := p["access_token"]; !ok {
						return errors.New("Token response did not include access_token")
					}
					return nil
				},
				OnNonJSONError: func(*http.Response) error {
					return errors.New("Token endpoint returned a non-JSON error response")
				},
				OnError: func(_ *http.Response, p map[string]any) error {
					return fmt.Errorf("error=%s desc=%s", pyNone(p["error"]), pyNone(p["error_description"]))
				},
				OnTimeout: func() error { return errors.New("device code expired") },
			}
			got, err := PollDeviceToken(opt)
			if posts != c.Posts {
				t.Fatalf("posts %d want %d", posts, c.Posts)
			}
			if !floatSlicesEq(clock.Sleeps, c.Sleeps) {
				t.Fatalf("sleeps %v want %v", clock.Sleeps, c.Sleeps)
			}
			if c.Error != "" {
				if err == nil {
					t.Fatal("want error")
				}
				name := errorName(err)
				if name != c.Error {
					t.Fatalf("error type %s want %s (%v)", name, c.Error, err)
				}
				if err.Error() != c.Message && !strings.HasPrefix(err.Error(), strings.Split(c.Message, "\n")[0]) {
					// HTTPStatusError: compare the first line; httpx wording is ported.
					if c.Error != "HTTPStatusError" || !strings.Contains(err.Error(), fmt.Sprintf("%d", statusOf(err))) {
						t.Fatalf("message %q want %q", err.Error(), c.Message)
					}
				}
				var cause *string
				if tw, ok := err.(*TimeoutWithCause); ok {
					s := tw.Cause.Error()
					cause = &s
				}
				switch {
				case c.Cause == nil && cause != nil:
					t.Fatalf("unexpected cause %v", *cause)
				case c.Cause != nil && (cause == nil || *cause != *c.Cause):
					t.Fatalf("cause %v want %v", cause, c.Cause)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if pyJSON(got) != pyJSON(c.Payload) {
				t.Fatalf("%s != %s", pyJSON(got), pyJSON(c.Payload))
			}
		})
	}
}

func floatSlicesEq(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func errorName(err error) string {
	switch err.(type) {
	case *HTTPStatusError:
		return "HTTPStatusError"
	case *TimeoutWithCause:
		return "TimeoutError"
	}
	if errors.Is(err, ErrDeviceFlowCancelled) {
		return "DeviceFlowCancelled"
	}
	msg := err.Error()
	switch {
	case strings.HasPrefix(msg, "Token response did not include"):
		return "ValueError"
	case strings.HasPrefix(msg, "error="):
		return "RuntimeError"
	case msg == "device code expired":
		return "TimeoutError"
	}
	return fmt.Sprintf("%T", err)
}

func statusOf(err error) int {
	if e, ok := err.(*HTTPStatusError); ok {
		return e.StatusCode
	}
	return 0
}

func pyNone(v any) string {
	if v == nil {
		return "None"
	}
	return fmt.Sprint(v)
}

func pyJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestPKCEAndJWTHelpers(t *testing.T) {
	v := PKCECodeVerifier(64)
	if len(v) == 0 || strings.ContainsAny(v, "+/=") {
		t.Fatalf("verifier %q", v)
	}
	ch := PKCECodeChallenge("abc")
	if ch != "ungWv48Bz-pBQUDeXa4iI7ADYaOWF3qctBD_YfIAFa0" {
		t.Fatal(ch)
	}
	claims := DecodeJWTClaims("eyJhbGciOiJub25lIn0.eyJzdWIiOiJURVNUT05MWS11In0.")
	if claims["sub"] != "TESTONLY-u" {
		t.Fatalf("%v", claims)
	}
	if len(DecodeJWTClaims("not.a.jwt.extra")) != 0 || len(DecodeJWTClaims("")) != 0 {
		t.Fatal("bad jwt")
	}
	if !IsExpiring(nil, 0) || !IsExpiring("", 0) {
		t.Fatal("missing expiry is expiring")
	}
	_ = bytes.MinRead
}

func TestParseRetryAfter(t *testing.T) {
	h := http.Header{}
	h.Set("Retry-After", "7")
	if v, ok := ParseRetryAfterSeconds(h); !ok || v != 7 {
		t.Fatal(v, ok)
	}
	h = http.Header{}
	h.Set("retry-after", "1.5")
	if v, ok := ParseRetryAfterSeconds(h); !ok || v != 1.5 {
		t.Fatal(v)
	}
	if _, ok := ParseRetryAfterSeconds(http.Header{}); ok {
		t.Fatal("empty")
	}
}
