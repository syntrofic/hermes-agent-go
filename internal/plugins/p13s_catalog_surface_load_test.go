package plugins_test

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestCatalogSurfaceHelpersFixtureOnly(t *testing.T) {
	if !plugins.LooksLikeCatalogName("testonly-plug") {
		t.Fatal("name")
	}
	if plugins.LooksLikeCatalogName("TESTONLY/owner-repo") {
		t.Fatal("owner/repo is not bare catalog name")
	}
	block := plugins.RemovedFromCatalogInstallBlock("testonly-plug", "TESTONLY-kill", "")
	if !strings.Contains(block, "blocked from installation") {
		t.Fatalf("%q", block)
	}
	old := map[string]map[string]struct{}{"tools": plugins.StringSet("old")}
	neu := map[string]map[string]struct{}{"tools": plugins.StringSet("old", "new-tool")}
	msg := plugins.RepinConsentRequiredMessage("testonly-plug", "deadbeefcafebabe", plugins.SurfaceDelta(old, neu))
	if !strings.Contains(msg, "tools: new-tool") {
		t.Fatalf("%q", msg)
	}
}
