package redact

import (
	"fmt"
	"strings"
	"testing"
)

func TestProfileVaultBoundsNormalizationAndDepth(t *testing.T) {
	const profile = "vault-bounds"
	ClearProfileVaultValues(profile)
	t.Cleanup(func() { ClearProfileVaultValues(profile) })
	RegisterProfileVaultValue(profile, "secret\r\nvalue")
	if got := RedactProfileVaultValues(profile, "secretvalue / secret\r\nvalue"); strings.Count(got, redactedVaultValue) != 2 {
		t.Fatalf("CRLF normalization: %q", got)
	}
	for i := 0; i < 70; i++ {
		RegisterProfileVaultValue(profile, fmt.Sprintf("value-%02d", i))
	}
	if got := RedactProfileVaultValues(profile, "value-69"); got != redactedVaultValue {
		t.Fatalf("newest value was evicted: %q", got)
	}
	for i := 0; i < 70; i++ {
		RegisterProfileVaultValue(profile, fmt.Sprintf("next-%02d", i))
	}
	if got := RedactProfileVaultValues(profile, "value-69"); got != "value-69" {
		t.Fatalf("oldest value was not evicted: %q", got)
	}
	deep := strings.Repeat("[", 321) + `"value-69"` + strings.Repeat("]", 321)
	if got := RedactPreviewJSON(profile, deep); !strings.Contains(got, "[redacted: nesting limit]") {
		t.Fatalf("depth marker missing: %s", got)
	}
}

func TestProfileVaultReregistrationRefreshesRecency(t *testing.T) {
	const profile = "vault-recency"
	ClearProfileVaultValues(profile)
	t.Cleanup(func() { ClearProfileVaultValues(profile) })
	RegisterProfileVaultValue(profile, "oldest")
	RegisterProfileVaultValue(profile, "middle")
	RegisterProfileVaultValue(profile, "oldest")
	for i := 0; i < 63; i++ {
		RegisterProfileVaultValue(profile, fmt.Sprintf("fill-%02d", i))
	}
	if got := RedactProfileVaultValues(profile, "oldest"); got != redactedVaultValue {
		t.Fatalf("reregistered value did not become newest: %q", got)
	}
	RegisterProfileVaultValue(profile, "overflow")
	if got := RedactProfileVaultValues(profile, "middle"); got != "middle" {
		t.Fatalf("oldest value was not evicted first: %q", got)
	}
}
