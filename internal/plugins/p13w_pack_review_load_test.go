package plugins_test

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestPackReviewFromParsedFixture(t *testing.T) {
	sha := "ffffffffffffffffffffffffffffffffffffffff"
	text := "name: TESTONLY-review\nplugins:\n  - repo: TESTONLY/demo\n    ref: " + sha + "\n"
	pack, err := plugins.ParsePack(text, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	lines := plugins.PackReviewLines(pack, plugins.ResolvePackPlugins(pack, nil))
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "TESTONLY-review") || !strings.Contains(joined, "TESTONLY/demo") {
		t.Fatalf("%s", joined)
	}
	if !strings.Contains(joined, "never bulk-grants") {
		t.Fatalf("%s", joined)
	}
}
