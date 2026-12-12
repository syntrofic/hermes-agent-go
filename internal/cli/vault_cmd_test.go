package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestVaultLocalCommands(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", root)
	t.Setenv("PATH", root)
	t.Setenv("COLUMNS", "200")
	t.Setenv("NO_COLOR", "1")
	for _, tc := range []struct {
		argv     []string
		fragment string
	}{
		{[]string{"vault"}, "Vault is empty."},
		{[]string{"vault", "rm", "missing"}, "No vault item with handle 'missing'"},
		{[]string{"vault", "key"}, "Vault key: none yet"},
		{[]string{"vault", "key", "migrate", "--to", "file"}, "No vault key exists yet."},
		{[]string{"vault", "sources"}, "1Password"},
		{[]string{"vault", "sources", "--disable", "bitwarden"}, "Bitwarden off"},
		{[]string{"vault", "sources", "--enable", "bitwarden"}, "Bitwarden on"},
	} {
		code, out, err := run(tc.argv...)
		if code != 0 || err != "" || !strings.Contains(out, tc.fragment) {
			t.Fatalf("%v returned %d %q %q", tc.argv, code, out, err)
		}
	}
	code, out, err := runWithStdin("Testing only\nhttps://example.invalid\n\nuser@example.invalid\nSYNTHETIC-ONLY\n\n", "vault", "add", "--kind", "login")
	id := regexp.MustCompile(`vault_[a-f0-9]{12}`).FindString(out)
	if code != 0 || id == "" || err != "" || strings.Contains(out, "SYNTHETIC-ONLY") {
		t.Fatal("failed to store hidden vault input")
	}
	code, out, err = run("vault", "list")
	if code != 0 || err != "" || !strings.Contains(out, id) || !strings.Contains(out, "Testing only") || strings.Contains(out, "SYNTHETIC-ONLY") {
		t.Fatal("bad vault metadata projection")
	}
	if _, err := os.Stat(filepath.Join(root, "vault", "vault.json.enc")); err != nil {
		t.Fatal(err)
	}
	code, out, err = run("vault", "rm", id)
	if code != 0 || err != "" || !strings.Contains(out, "Removed "+id) {
		t.Fatal(code, out, err)
	}
	if _, out, _ = run("vault"); !strings.Contains(out, "Vault is empty.") {
		t.Fatal("removal failed")
	}
}
