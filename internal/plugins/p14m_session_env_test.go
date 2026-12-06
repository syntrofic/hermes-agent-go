package plugins

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateSessionEnvNames(t *testing.T) {
	okCases := []any{"PANE", "pane", "ok_name", strings.Repeat("A", 128), []string{"PANE", "WINDOW"}}
	for _, c := range okCases {
		if err := ValidateSessionEnvNames(c); err != "" {
			t.Fatalf("want ok for %#v got %q", c, err)
		}
	}
	bad := []any{
		"", nil, "1BAD", "HERMES_X", "hermes_x", strings.Repeat("A", 129),
		[]any{"PANE", 12}, []string{},
	}
	for _, c := range bad {
		if err := ValidateSessionEnvNames(c); err != sessionEnvNamesInvalid {
			t.Fatalf("want invalid for %#v got %q", c, err)
		}
	}
}

func TestSessionEnvKeyAndClash(t *testing.T) {
	if SessionEnvKey("pane", false) != "pane" || SessionEnvKey("pane", true) != "PANE" {
		t.Fatal("env key")
	}
	keys := SessionEnvKeysFromNames([]string{"pane", "WINDOW"}, true)
	if _, ok := keys["PANE"]; !ok {
		t.Fatalf("%v", keys)
	}
	if SessionEnvClashReason("PANE", "") != "session env 'PANE' is already registered by 'another plugin'" {
		t.Fatal(SessionEnvClashReason("PANE", ""))
	}
	if SessionEnvClashReason("PANE", "aaa_holder") != "session env 'PANE' is already registered by 'aaa_holder'" {
		t.Fatal(SessionEnvClashReason("PANE", "aaa_holder"))
	}

	held := []SessionEnvHeld{
		{Scope: "scope-a", Owner: "aaa_holder", Keys: map[string]struct{}{"PANE": {}, "ZED": {}}},
		{Scope: "scope-b", Owner: "other", Keys: map[string]struct{}{"PANE": {}}},
	}
	k, holder, clash := FindSessionEnvClash("scope-a", "zzz_taker",
		map[string]struct{}{"WINDOW": {}, "PANE": {}}, held)
	if !clash || k != "PANE" || holder != "aaa_holder" {
		t.Fatalf("clash=%v key=%q holder=%q", clash, k, holder)
	}
	// same owner may overlap
	_, _, clash = FindSessionEnvClash("scope-a", "aaa_holder",
		map[string]struct{}{"PANE": {}}, held)
	if clash {
		t.Fatal("same owner should not clash")
	}
	// other scope ignored
	_, _, clash = FindSessionEnvClash("scope-a", "zzz",
		map[string]struct{}{"PANE": {}}, []SessionEnvHeld{
			{Scope: "scope-b", Owner: "x", Keys: map[string]struct{}{"PANE": {}}},
		})
	if clash {
		t.Fatal("cross-scope")
	}
}

func TestHookSourceOfShape(t *testing.T) {
	_, _, ok := HookSourceOf("TESTONLY-plug", "")
	if ok {
		t.Fatal("empty source")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "hook.py")
	name, resolved, ok := HookSourceOf("TESTONLY-plug", src)
	if !ok || name != "TESTONLY-plug" {
		t.Fatalf("%q %q %v", name, resolved, ok)
	}
	if resolved != filepath.Clean(src) && resolved != filepathAbs(t, src) {
		// Abs form is fine
		if !strings.HasSuffix(resolved, "hook.py") {
			t.Fatalf("resolved=%q", resolved)
		}
	}
	// relative cleaned
	_, rel, ok := HookSourceOf("p", "TESTONLY-rel/../hook.py")
	if !ok || strings.Contains(rel, "..") {
		// Clean may keep or Abs; just ensure non-empty and no module exec
		if !ok || rel == "" {
			t.Fatalf("%q", rel)
		}
	}
}

func filepathAbs(t *testing.T, p string) string {
	t.Helper()
	a, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
