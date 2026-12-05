package plugins

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func TestValidCapabilityIDsCount(t *testing.T) {
	ids := ValidCapabilityIDs()
	if len(ids) != 10 {
		t.Fatalf("%d ids: %v", len(ids), ids)
	}
	if ids[0] != "conversation.cards" || ids[len(ids)-1] != "tools.override" {
		t.Fatalf("sort: %v", ids)
	}
}

func TestParseDeclaredCapabilitiesParity(t *testing.T) {
	if ParseDeclaredCapabilities(nil) != nil {
		t.Fatal("nil")
	}
	if len(ParseDeclaredCapabilities("tools.override")) != 0 {
		t.Fatal("non-list")
	}
	got := ParseDeclaredCapabilities([]any{
		"tools.override",
		"unknown.cap",
		123,
		" tools.override ",
		"llm.model_override",
		"llm.side_question",
	})
	want := []string{"tools.override", "llm.model_override", "llm.side_question"}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%v", got)
		}
	}
}

func TestCapabilitySetHashParity(t *testing.T) {
	a := CapabilitySetHash([]string{"llm.model_override", "tools.override"})
	b := CapabilitySetHash([]string{"tools.override", "llm.model_override", "tools.override"})
	if a != b {
		t.Fatalf("%s vs %s", a, b)
	}
	canon := "llm.model_override\ntools.override"
	sum := sha256.Sum256([]byte(canon))
	if a != hex.EncodeToString(sum[:]) {
		t.Fatalf("want official hash %s got %s", hex.EncodeToString(sum[:]), a)
	}
}

func TestCapabilityDescriptionTypography(t *testing.T) {
	d := CapabilityDescription("tools.override")
	if !strings.Contains(d, "Replace built-in tools") {
		t.Fatalf("%q", d)
	}
	if CapabilityDescription("nope") != "" {
		t.Fatal("unknown")
	}
}
