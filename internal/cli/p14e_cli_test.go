package cli

import (
	"strings"
	"testing"
)

func TestPluginsUnknownAndMutatorsRefuse(t *testing.T) {
	oneshotHome(t)
	// Unknown subcommand: official argparse "Did you mean" typography (exit 2).
	code, so, se := run("plugins", "upgrade", "testonly-x")
	if code != 2 || so != "" {
		t.Fatalf("upgrade exit %d out=%q err=%q", code, so, se)
	}
	if !strings.Contains(se, "'upgrade' is not a `hermes plugins` command.") ||
		!strings.Contains(se, "Did you mean: update?") ||
		!strings.Contains(se, "Run `hermes plugins --help` to see all commands.") {
		t.Fatalf("typography: %q", se)
	}

	for _, args := range [][]string{
		{"plugins", "uninstall", "testonly-x"},
		{"plugins", "pin", "testonly-x"},
		{"plugins", "unpin", "testonly-x"},
		{"plugins", "login", "testonly-x"},
		{"plugins", "logout", "testonly-x"},
	} {
		code, so, se := run(args...)
		if code == 70 {
			if so != "" || !strings.Contains(se, "not implemented yet in hermes-agent-go") {
				t.Fatalf("%v exit70 bad stderr=%q", args, se)
			}
			continue
		}
		if code == 2 && strings.Contains(se, "is not a `hermes plugins` command.") {
			continue
		}
		t.Fatalf("%v exit %d stdout=%q stderr=%q", args, code, so, se)
	}
}
