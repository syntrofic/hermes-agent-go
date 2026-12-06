package plugins

import (
	"strings"
	"testing"
)

func TestTrustUpdateURLRefuseTypography(t *testing.T) {
	noRow := TrustUpdateNoProvenanceError("TESTONLY-p")
	if !strings.Contains(noRow, "has no provenance row") || !strings.Contains(noRow, "nothing to trust") {
		t.Fatalf("no row: %q", noRow)
	}
	nothing := TrustUpdateNothingMessage("TESTONLY-p")
	if !strings.Contains(nothing, "Nothing to trust:") || !strings.Contains(nothing, "no update_url mismatch") {
		t.Fatalf("nothing: %q", nothing)
	}
	httpsErr, err := HTTPSUpdateURL("http://example.invalid/feed.yml")
	if err == nil || httpsErr != "" {
		t.Fatal("expected https refuse")
	}
	ref := TrustUpdateHTTPSRefuseError("TESTONLY-p", err.Error())
	if !strings.Contains(ref, "Not trusted.") || !strings.Contains(ref, "https://") {
		t.Fatalf("https refuse: %q", ref)
	}
	ok := TrustUpdateSuccessLines("TESTONLY-p", "", "https://example.invalid/feed.yml")
	if !strings.Contains(ok, "✓ Trusted TESTONLY-p update_url:") {
		t.Fatalf("success: %q", ok)
	}
	if !strings.Contains(ok, "old: (none)") || !strings.Contains(ok, "new: https://example.invalid/feed.yml") {
		t.Fatalf("success lines: %q", ok)
	}
}

func TestPlanTrustUpdateURL(t *testing.T) {
	p := PlanTrustUpdateURL("TESTONLY-a", false, "", false, "", false)
	if p.Outcome != TrustUpdateRefuseNoRow {
		t.Fatalf("no row: %+v", p)
	}
	p = PlanTrustUpdateURL("TESTONLY-a", true, "https://a.example/feed.yml", true, "https://a.example/feed.yml", true)
	if p.Outcome != TrustUpdateNothing {
		t.Fatalf("same: %+v", p)
	}
	p = PlanTrustUpdateURL("TESTONLY-a", true, "", false, "", false)
	if p.Outcome != TrustUpdateNothing {
		t.Fatalf("both none: %+v", p)
	}
	p = PlanTrustUpdateURL("TESTONLY-a", true, "", true, "", true) // empty string → None
	if p.Outcome != TrustUpdateNothing {
		t.Fatalf("empty→none: %+v", p)
	}
	p = PlanTrustUpdateURL("TESTONLY-a", true, "https://a.example/feed.yml", true, "http://evil.example/feed.yml", true)
	if p.Outcome != TrustUpdateRefuseHTTPS {
		t.Fatalf("http: %+v", p)
	}
	p = PlanTrustUpdateURL("TESTONLY-a", true, "https://a.example/feed.yml", true, "https://b.example/feed.yml", true)
	if p.Outcome != TrustUpdateWouldTrust {
		t.Fatalf("mismatch trust: %+v", p)
	}
	if p.OldURL != "https://a.example/feed.yml" || p.NewURL != "https://b.example/feed.yml" {
		t.Fatalf("urls: %+v", p)
	}
	if !strings.Contains(p.Message, "old: https://a.example/feed.yml") {
		t.Fatalf("msg: %q", p.Message)
	}
	// clear saved url when manifest drops it
	p = PlanTrustUpdateURL("TESTONLY-a", true, "https://a.example/feed.yml", true, "", false)
	if p.Outcome != TrustUpdateWouldTrust || p.NewURL != "" {
		t.Fatalf("clear: %+v", p)
	}
	if !strings.Contains(p.Message, "new: (none)") {
		t.Fatalf("clear msg: %q", p.Message)
	}
	// introduce url where none saved
	p = PlanTrustUpdateURL("TESTONLY-a", true, "", false, "https://c.example/feed.yml", true)
	if p.Outcome != TrustUpdateWouldTrust || p.OldURL != "" || p.NewURL != "https://c.example/feed.yml" {
		t.Fatalf("introduce: %+v", p)
	}
}

func TestCatalogRepinRefuseTypography(t *testing.T) {
	miss := CatalogNoLongerInCatalogError("TESTONLY-cat")
	if !strings.Contains(miss, "is no longer in the catalog") {
		t.Fatalf("missing: %q", miss)
	}
	held := CatalogRepinHeldHermesError(
		"TESTONLY-cat", "abcdef0123456789",
		"TESTONLY-cat needs Hermes >=9.9.9; this is 0.23.6.",
		"11111111aaaaaaaa", "hermes update")
	if !strings.Contains(held, "Update of TESTONLY-cat to abcdef01 not applied:") {
		t.Fatalf("held: %q", held)
	}
	if !strings.Contains(held, "stays at 11111111") || !strings.Contains(held, "`hermes update`") {
		t.Fatalf("held parts: %q", held)
	}
	heldEmpty := CatalogRepinHeldHermesError("TESTONLY-cat", "deadbeef", "held-text", "", "")
	if !strings.Contains(heldEmpty, "stays at its installed version") {
		t.Fatalf("held empty sha: %q", heldEmpty)
	}
	at := CatalogAlreadyAtPinLine("TESTONLY-inst", "abcdef0123456789")
	if at != "✓ Plugin TESTONLY-inst is already at catalog pin abcdef01." {
		t.Fatalf("at pin: %q", at)
	}
	up := CatalogUpdatedToPinLine("TESTONLY-inst", "abcdef0123456789")
	if up != "✓ Plugin TESTONLY-inst updated to abcdef01." {
		t.Fatalf("updated: %q", up)
	}
	if CatalogRepinCheckingLine("TESTONLY-p") != "Checking catalog pin for TESTONLY-p..." {
		t.Fatal("checking line")
	}
	if !strings.Contains(CatalogRepinNonInteractiveRefuse(), "update NOT applied (fail closed)") {
		t.Fatal("noninteractive")
	}
	if !strings.Contains(CatalogRepinWideningHeader("TESTONLY-p"), "The new pin of TESTONLY-p adds:") {
		t.Fatal("widening header")
	}
}

func TestPlanCatalogRepinGate(t *testing.T) {
	sha := "abcdef0123456789ffff"
	p := PlanCatalogRepinGate("TESTONLY-cat", "TESTONLY-inst", false, "", false, sha, "", "", "", nil, false)
	if p.Outcome != CatalogRepinMissingEntry {
		t.Fatalf("missing: %+v", p)
	}
	p = PlanCatalogRepinGate("TESTONLY-cat", "TESTONLY-inst", true, "TESTONLY-recalled", false, sha, "", "", "", nil, false)
	if p.Outcome != CatalogRepinRemoved || !strings.Contains(p.Message, "TESTONLY-recalled") {
		t.Fatalf("removed: %+v", p)
	}
	p = PlanCatalogRepinGate("TESTONLY-cat", "TESTONLY-inst", true, "", true, sha, sha, "", "", nil, false)
	if p.Outcome != CatalogRepinAlreadyAtPin {
		t.Fatalf("at pin: %+v", p)
	}
	heldTxt := "TESTONLY-cat needs Hermes >=9.9.9; this is 0.23.6."
	p = PlanCatalogRepinGate("TESTONLY-cat", "TESTONLY-inst", true, "", false, sha, "11111111aaaaaaaa", heldTxt, "hermes update", nil, false)
	if p.Outcome != CatalogRepinHeldHermes {
		t.Fatalf("held: %+v", p)
	}
	delta := map[string][]string{"tools": {"TESTONLY-tool"}}
	p = PlanCatalogRepinGate("TESTONLY-cat", "TESTONLY-inst", true, "", false, sha, "oldsha000", "", "", delta, false)
	if p.Outcome != CatalogRepinConsentNeed {
		t.Fatalf("consent: %+v", p)
	}
	if !strings.Contains(p.Message, "Confirm to continue.") {
		t.Fatalf("consent msg: %q", p.Message)
	}
	p = PlanCatalogRepinGate("TESTONLY-cat", "TESTONLY-inst", true, "", false, sha, "oldsha000", "", "", delta, true)
	if p.Outcome != CatalogRepinWouldRepin {
		t.Fatalf("would: %+v", p)
	}
	p = PlanCatalogRepinGate("TESTONLY-cat", "TESTONLY-inst", true, "", false, sha, "oldsha000", "", "", nil, false)
	if p.Outcome != CatalogRepinWouldRepin {
		t.Fatalf("no delta would: %+v", p)
	}
}
