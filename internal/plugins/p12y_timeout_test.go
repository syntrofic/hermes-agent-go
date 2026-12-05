package plugins

import (
	"math"
	"strings"
	"testing"
)

func TestValidateServerTimeoutAccepts(t *testing.T) {
	for _, v := range []any{float64(1), float64(1000), float64(platformTimeoutMax), 30} {
		if err := validateServerTimeout("trade", v); err != nil {
			t.Fatalf("%v: %v", v, err)
		}
	}
}

func TestValidateServerTimeoutRejects(t *testing.T) {
	want := "server declaration 'trade' timeout must be positive seconds within the platform wait limit"
	for _, v := range []any{true, nil, "1000", float64(0), float64(-1), math.Inf(1), math.NaN(), float64(platformTimeoutMax) + 1} {
		err := validateServerTimeout("trade", v)
		if err == nil || err.Error() != want {
			t.Fatalf("%v: got %v want %q", v, err, want)
		}
	}
}

func TestValidateSSERejectTypography(t *testing.T) {
	err := validateSSEReject(map[string]any{"type": "sse", "url": "http://127.0.0.1:9"})
	if err == nil || err.Error() != "portable sse transport is not supported" {
		t.Fatalf("well-formed: %v", err)
	}
	err = validateSSEReject(map[string]any{"type": "sse"}) // missing url
	if err == nil || err.Error() != "invalid remote entry" {
		t.Fatalf("missing url: %v", err)
	}
	err = validateSSEReject(map[string]any{"type": "sse", "url": "http://127.0.0.1:9", "extra": true})
	if err == nil || err.Error() != "invalid remote entry" {
		t.Fatalf("extra field: %v", err)
	}
	err = validateSSEReject(map[string]any{
		"type": "sse", "url": "https://example.test/sse",
		"headers": map[string]any{"X-A": "a", "x-a": "b"},
	})
	if err == nil || err.Error() != "invalid remote entry" {
		t.Fatalf("dup headers: %v", err)
	}
}

func TestValidateSSEStillUnsupportedMessage(t *testing.T) {
	msg := validateSSEReject(map[string]any{"type": "sse", "url": "https://example.test/sse"}).Error()
	if !strings.Contains(msg, "portable sse transport is not supported") {
		t.Fatal(msg)
	}
}
