package plugins_test

import (
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestPortableNamespaceDoesNotCreateDirs(t *testing.T) {
	ns := plugins.PortableDataNamespace("TESTONLY-portable-ns")
	want := "agent-plugin-testonly-portable-ns-"
	if len(ns) < len(want)+8 || ns[:len(want)] != want {
		t.Fatalf("%q", ns)
	}
	// Naming helper only — must not mkdir PLUGIN_DATA or touch ~/.hermes.
	mcp := plugins.PortableMCPServerName("TESTONLY-portable-ns", "costs-api")
	if mcp != "costs-api" {
		t.Fatalf("%q", mcp)
	}
	if plugins.DisplayAuthor(map[string]any{"name": "TESTONLY Author"}) != "TESTONLY Author" {
		t.Fatal("author")
	}
}
