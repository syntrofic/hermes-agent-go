package plugins

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPublishStagedRegistrationsSelection(t *testing.T) {
	var published []string
	active := NewPluginRegistration("context_reference", "pref", "TESTONLY-plug", nil,
		WithPublish(func() { published = append(published, "active") }))
	noPub := NewPluginRegistration("tool", "t", "TESTONLY-plug", nil)
	disposed := NewPluginRegistration("context_reference", "old", "TESTONLY-plug", nil,
		WithPublish(func() { published = append(published, "disposed") }))
	disposed.Dispose()

	staged := []*PluginRegistration{active, noPub, disposed, nil}
	sel := SelectStagedForPublish(staged)
	if len(sel) != 1 || sel[0] != active {
		t.Fatalf("%v", sel)
	}

	got, cleared := PublishStagedRegistrations(staged)
	if len(got) != 1 || got[0] != active {
		t.Fatalf("published handles %v", got)
	}
	if cleared != nil {
		t.Fatalf("cleared=%v", cleared)
	}
	if len(published) != 1 || published[0] != "active" {
		t.Fatalf("callbacks %v", published)
	}
	// disposed publish must not run
	if len(published) != 1 {
		t.Fatal("disposed publish ran")
	}
}

func TestMissingInitPyTypography(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "TESTONLY-plug")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	want := "No __init__.py in " + dir
	if MissingInitPyError(dir) != want {
		t.Fatalf("%q", MissingInitPyError(dir))
	}
	if err := RequireInitPy(dir); err != want {
		t.Fatalf("require missing: %q", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("# TESTONLY\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RequireInitPy(dir); err != "" {
		t.Fatalf("present: %q", err)
	}
}
