package plugins

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureDefaultsReportsPendingDefaultsAsOwed(t *testing.T) {
	cat := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(cat, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("testonly-default.yaml", "name: testonly-default\nrepo: https://example.invalid/TESTONLY/default\nsha: 0123456789abcdef0123456789abcdef01234567\ntier: official\ndefault: true\ndescription: d\n")
	write("testonly-optional.yaml", "name: testonly-optional\nrepo: https://example.invalid/TESTONLY/optional\nsha: 0123456789abcdef0123456789abcdef01234567\ntier: official\ndescription: d\n")
	t.Setenv("HERMES_PLUGIN_CATALOG", cat)
	home := t.TempDir()
	code, p := EnsureDefaults(context.Background(), EnsureOptions{Homes: []string{home}})
	if code != EnsureExitOwed || p.State != "owed" || len(p.Owed) != 1 || p.Owed[0] != "testonly-default" {
		t.Fatalf("code %d payload %+v", code, p)
	}
	if err := os.MkdirAll(filepath.Join(home, "plugins", "testonly-default"), 0o755); err != nil {
		t.Fatal(err)
	}
	code, p = EnsureDefaults(context.Background(), EnsureOptions{Homes: []string{home}})
	if code != EnsureExitOK || p.State != "nothing-pending" {
		t.Fatalf("code %d payload %+v", code, p)
	}
}
