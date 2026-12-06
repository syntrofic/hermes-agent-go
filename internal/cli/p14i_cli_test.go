package cli

import (
	"strings"
	"testing"
)

func TestPluginsBareAndInfoStaySafe(t *testing.T) {
	oneshotHome(t)
	// bare `plugins` may toggle (unimplemented) or argparse — must not succeed mutating
	code, so, se := run("plugins")
	if code == 0 {
		t.Fatalf("bare plugins must not succeed silently: out=%q", so)
	}
	if code == 70 && !strings.Contains(se, "not implemented yet in hermes-agent-go") && so == "" {
		t.Fatalf("exit70 typography: %q", se)
	}
	if code != 70 && code != 2 && code != 1 {
		t.Fatalf("unexpected exit %d out=%q err=%q", code, so, se)
	}
}
