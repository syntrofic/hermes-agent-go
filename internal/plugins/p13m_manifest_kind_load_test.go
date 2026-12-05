package plugins_test

import (
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestManifestKindFromFixtureSourceSnippet(t *testing.T) {
	// Fixture source snippet only — no import / no real plugin dir walk.
	src := "# TESTONLY fixture\nfrom hermes import MemoryProvider\n"
	kind := plugins.ManifestKind(map[string]any{}, src)
	if kind != "exclusive" {
		t.Fatalf("%q", kind)
	}
	err := plugins.RequiresHermesError(">=0.23.6", "0.23.6")
	if err != "" {
		t.Fatalf("%q", err)
	}
	err = plugins.RequiresHermesError(">0.23.6", "0.23.6")
	if err != "requires hermes >0.23.6, running 0.23.6" {
		t.Fatalf("%q", err)
	}
}
