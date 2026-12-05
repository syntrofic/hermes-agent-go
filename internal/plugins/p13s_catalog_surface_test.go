package plugins

import (
	"strings"
	"testing"
)

func TestLooksLikeCatalogNameParity(t *testing.T) {
	ok := []string{"firecrawl", "a", "x_9-z"}
	for _, s := range ok {
		if !LooksLikeCatalogName(s) {
			t.Fatalf("%q", s)
		}
	}
	bad := []string{"", "Owner/Repo", `a\b`, "https://x", "git@x", "UPPER", "has space", "a/b"}
	for _, s := range bad {
		if LooksLikeCatalogName(s) {
			t.Fatalf("should reject %q", s)
		}
	}
}

func TestRemovedAndNotFoundMessages(t *testing.T) {
	got := RemovedFromCatalogInstallBlock("demo", "TESTONLY-reason", "2026-01-02")
	if !strings.Contains(got, "blocked from installation") || !strings.Contains(got, "TESTONLY-reason") {
		t.Fatalf("%q", got)
	}
	if !strings.Contains(got, "removed 2026-01-02") {
		t.Fatalf("%q", got)
	}
	got = CatalogNameNotFoundMessage("nope")
	if !strings.Contains(got, "not in the Hermes plugin catalog") || !strings.Contains(got, "hermes plugins search") {
		t.Fatalf("%q", got)
	}
	got = RefuseIncompatibleHermesMessage("demo", ">=99.0.0", "0.23.6", "hermes update")
	if !strings.Contains(got, "demo needs Hermes >=99.0.0; this is 0.23.6.") {
		t.Fatalf("%q", got)
	}
	if !strings.Contains(got, "Update Hermes (`hermes update`)") {
		t.Fatalf("%q", got)
	}
}

func TestSurfaceDeltaAndRepinConsent(t *testing.T) {
	old := map[string]map[string]struct{}{
		"tools": StringSet("a"),
		"desktop": StringSet("plugin.js"),
	}
	neu := map[string]map[string]struct{}{
		"tools":  StringSet("a", "b"),
		"hooks":  StringSet("h1"),
		"desktop": StringSet("desktop/plugin.js"),
	}
	delta := SurfaceDelta(old, neu)
	if len(delta["tools"]) != 1 || delta["tools"][0] != "b" {
		t.Fatalf("tools %v", delta["tools"])
	}
	if _, ok := delta["desktop"]; ok {
		t.Fatal("desktop presence already set → no widen")
	}
	if len(delta["hooks"]) != 1 || delta["hooks"][0] != "h1" {
		t.Fatalf("hooks %v", delta["hooks"])
	}
	msg := RepinConsentRequiredMessage("demo", "abcdef012345", delta)
	if !strings.Contains(msg, "Updating 'demo' to abcdef01 adds") {
		t.Fatalf("%q", msg)
	}
	if !strings.Contains(msg, "Confirm to continue.") {
		t.Fatalf("%q", msg)
	}
	// desktop newly appearing
	delta2 := SurfaceDelta(map[string]map[string]struct{}{}, map[string]map[string]struct{}{
		"desktop": StringSet("plugin.js"),
	})
	if len(delta2["desktop"]) != 1 {
		t.Fatalf("%v", delta2)
	}
}

func TestSkipPreserveAndRevisionOwned(t *testing.T) {
	if !SkipPreserveName("__pycache__") || !SkipPreserveName("x.pyc") || !SkipPreserveName(".git") {
		t.Fatal("skip")
	}
	if SkipPreserveName("config.yaml") {
		t.Fatal("user file")
	}
	for _, rel := range []string{"plugin.yaml", "src/main.py", "desktop/plugin.js", "foo.mjs", "dashboard/x"} {
		if !RevisionOwnedWithoutGit(rel) {
			t.Fatalf("%q", rel)
		}
	}
	if RevisionOwnedWithoutGit("notes/readme.md") {
		t.Fatal("user notes")
	}
}
