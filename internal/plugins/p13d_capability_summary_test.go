package plugins

import "testing"

func TestEntryCapabilitySummaryEmpty(t *testing.T) {
	e := CatalogEntry{
		Name: "testonly-x", Tier: "community", Maintainer: "TESTONLY",
		Description: "Alpha fixture",
	}
	want := "testonly-x (community, maintained by TESTONLY) Alpha fixture This plugin declares no tools, hooks, middleware, or env vars."
	if got := EntryCapabilitySummary(e); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestEntryCapabilitySummaryToolsOnly(t *testing.T) {
	e := CatalogEntry{
		Name: "testonly-x", Tier: "community", Maintainer: "TESTONLY",
		Capabilities: CatalogCaps{ProvidesTools: []string{"testonly_tool_a"}},
	}
	want := "testonly-x (community, maintained by TESTONLY) This plugin registers tool(s): testonly_tool_a."
	if got := EntryCapabilitySummary(e); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestEntryCapabilitySummaryFull(t *testing.T) {
	e := CatalogEntry{
		Name: "testonly-x", Tier: "community", Maintainer: "TESTONLY",
		Description:    "With platforms",
		Platforms:      []string{"linux", "win32"},
		RequiresHermes: ">=0.23.6",
		KnownIssues:    []string{"TESTONLY issue A", "TESTONLY issue B"},
		Capabilities: CatalogCaps{
			ProvidesTools: []string{"t1"},
			ProvidesHooks: []string{"h1"},
			RequiresEnv:   []string{"TESTONLY_KEY"},
		},
	}
	want := "testonly-x (community, maintained by TESTONLY) With platforms This plugin registers tool(s): t1; hook(s): h1; requires env var(s): TESTONLY_KEY. Platforms: linux, win32. Requires Hermes >=0.23.6. Known issues: TESTONLY issue A; TESTONLY issue B."
	if got := EntryCapabilitySummary(e); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}
