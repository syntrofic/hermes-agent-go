package plugins_test

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestResolveFakeGitIdentifierNoNetwork(t *testing.T) {
	url, sub, err := plugins.ResolveGitURL("TESTONLY/demo-plugin#extensions/desk")
	if err != nil {
		t.Fatal(err)
	}
	if url != "https://github.com/TESTONLY/demo-plugin.git" || sub != "extensions/desk" {
		t.Fatalf("%q %q", url, sub)
	}
	// Naming / message only — no clone.
	msg := plugins.CloneFailureMessage(url, "TESTONLY-offline")
	if !strings.Contains(msg, "TESTONLY-offline") {
		t.Fatalf("%q", msg)
	}
	root := t.TempDir()
	target, err := plugins.SanitizePluginName("gateway/TESTONLY", root, true)
	if err != nil || !strings.Contains(target, "TESTONLY") {
		t.Fatalf("%q %v", target, err)
	}
}
