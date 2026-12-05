package plugins

import (
	"strings"
	"testing"
)

func TestCatalogPinsVersionsRowsMaps(t *testing.T) {
	entries := []CatalogEntry{
		{Name: "testonly-a", SHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Version: "1.0.0", Title: "A"},
		{Name: "testonly-b", SHA: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Version: "", Title: ""},
		{Name: "testonly-c", SHA: "cccccccccccccccccccccccccccccccccccccccc", Version: "2.0", Title: "C"},
	}
	pins := CatalogPins(entries)
	if pins["testonly-a"] != entries[0].SHA || pins["testonly-b"] != entries[1].SHA || len(pins) != 3 {
		t.Fatalf("%#v", pins)
	}
	vers := CatalogVersions(entries)
	if len(vers) != 2 || vers["testonly-a"] != "1.0.0" || vers["testonly-c"] != "2.0" {
		t.Fatalf("%#v", vers)
	}
	p2, v2, t2 := CatalogRowsMaps(entries)
	if len(p2) != 3 || len(v2) != 2 || len(t2) != 2 || t2["testonly-c"] != "C" {
		t.Fatalf("%#v %#v %#v", p2, v2, t2)
	}
}

func TestLoginBackendProvenanceErrorTypography(t *testing.T) {
	if LoginBackendProvenanceError("bundled", nil, false, "") != "" {
		t.Fatal("bundled")
	}
	got := LoginBackendProvenanceError("project", nil, false, "")
	if !strings.Contains(got, LoginBackendRule) || !strings.Contains(got, "project .hermes/plugins directory") {
		t.Fatalf("%q", got)
	}
	got = LoginBackendProvenanceError("user", nil, false, "")
	if !strings.Contains(got, "not installed from the Hermes plugin catalog") {
		t.Fatalf("%q", got)
	}
	block := map[string]any{"name": "testonly-x", "tier": "community", "pin": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	got = LoginBackendProvenanceError("user", block, false, "")
	if !strings.Contains(got, "catalog entry 'testonly-x' is tier community") {
		t.Fatalf("%q", got)
	}
	block["tier"] = "verified"
	block["pin"] = ""
	got = LoginBackendProvenanceError("user", block, false, "")
	if !strings.Contains(got, "not at the catalog's reviewed pin") {
		t.Fatalf("%q", got)
	}
	block["pin"] = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if LoginBackendProvenanceError("user", block, false, "") != "" {
		t.Fatal("verified+pin should pass")
	}
	got = LoginBackendProvenanceError("user", block, true, "")
	if !strings.Contains(got, "--allow-removed") {
		t.Fatalf("%q", got)
	}
	got = BrowserPageBackendProvenanceError("entrypoint", nil, false)
	if !strings.Contains(got, BrowserPageBackendRule) || !strings.Contains(got, "pip entry point") {
		t.Fatalf("%q", got)
	}
}
