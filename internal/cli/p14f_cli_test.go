package cli

import "testing"

// v0.23.6 exposes check as a read-only alias of check-updates.
func TestPluginsCheckAlias(t *testing.T) {
	oneshotHome(t)
	for _, flags := range [][]string{nil, {"--json"}} {
		want, stdout, stderr := run(append([]string{"plugins", "check-updates"}, flags...)...)
		code, so, se := run(append([]string{"plugins", "check"}, flags...)...)
		if want != 0 || code != want || so != stdout || se != stderr {
			t.Fatalf("check %v: %d %q %q, check-updates: %d %q %q", flags, code, so, se, want, stdout, stderr)
		}
		if len(flags) > 0 && so != "[]\n" {
			t.Fatalf("unexpected empty check --json output: %q", so)
		}
	}
}
