package plugins

import (
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/version"
)

func TestCatalogDefaultHereParity(t *testing.T) {
	if version.Version != "0.23.6" {
		t.Fatalf("fixture assumes Version=0.23.6, got %s", version.Version)
	}
	cases := []struct {
		raw  any
		want bool
	}{
		{true, true},
		{false, false},
		{nil, false},
		{1, false},
		{">=0.23.6", true},
		{">=0.23.6, <2.0", true},
		{">0.23.6", false},
		{">=99.0.0", false},
		{"latest", false},
		{">=not-a-version", false},
		{"", false},
		{"  >=0.23.6  ", true},
	}
	for _, c := range cases {
		if got := catalogDefaultHere(c.raw); got != c.want {
			t.Fatalf("%v: got %v want %v", c.raw, got, c.want)
		}
	}
}

func TestCatalogDefaultSpecRequiresOfficialTier(t *testing.T) {
	raw := map[string]any{
		"name":        "testonly-default-spec",
		"repo":        "https://example.invalid/TESTONLY/default.git",
		"sha":         "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"description": "d",
		"maintainer":  "TESTONLY",
		"tier":        "community",
		"category":    "tools",
		"default":     ">=0.23.6",
	}
	e, ok := entryFromMapping(raw)
	if !ok {
		t.Fatal("parse")
	}
	if e.Default {
		t.Fatal("community must not keep default from spec")
	}
	raw["tier"] = "official"
	e, ok = entryFromMapping(raw)
	if !ok || !e.Default {
		t.Fatalf("official+spec: ok=%v default=%v", ok, e.Default)
	}
	raw["default"] = true
	e, ok = entryFromMapping(raw)
	if !ok || !e.Default {
		t.Fatalf("official+true: ok=%v default=%v", ok, e.Default)
	}
	raw["default"] = ">=99.0.0"
	e, ok = entryFromMapping(raw)
	if !ok || e.Default {
		t.Fatalf("future spec must not default: ok=%v default=%v", ok, e.Default)
	}
}
