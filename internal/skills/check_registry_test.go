package skills

import (
	"os"
	"path/filepath"
	"testing"
)

type revisionSource struct {
	UrlSource
	id, revision    string
	probes, fetches int
}

func (a *revisionSource) SourceID() string                         { return a.id }
func (a *revisionSource) CurrentRevision(identifier string) string { a.probes++; return a.revision }
func (a *revisionSource) Fetch(identifier string) *SkillBundle {
	a.fetches++
	return &SkillBundle{Files: map[string]string{"SKILL.md": "new"}}
}

func TestSkillsCheckPinsRegistryAndRevision(t *testing.T) {
	t.Setenv("HERMES_HOME", t.TempDir())
	if err := EnsureHubDirs(); err != nil {
		t.Fatal(err)
	}
	skill := filepath.Join(SkillsDir(), "example")
	if err := os.Mkdir(skill, 0700); err != nil {
		t.Fatal(err)
	}
	if err := NewLockFile().RecordInstall("example", "skills.sh", "pkg", "community", "safe", "old", "example", nil,
		map[string]any{"source_revision": "tree-A"}, nil); err != nil {
		t.Fatal(err)
	}
	other := &revisionSource{id: "other", revision: "tree-A"}
	main := &revisionSource{id: "skills-sh", revision: "tree-A"}
	check := func(status string, sources ...SkillSource) {
		t.Helper()
		got := CheckWithSources("example", sources)
		if len(got) != 1 || got[0].Status != status {
			t.Fatal(got)
		}
	}
	check("unavailable", other)
	check("up_to_date", other, main)
	if main.probes != 1 || main.fetches != 0 || other.fetches != 0 || other.probes != 0 {
		t.Fatal(main, other)
	}
	main.revision = "tree-B"
	check("update_available", other, main)
	main.revision = ""
	check("update_available", other, main)
	if main.probes != 3 || main.fetches != 2 || other.fetches != 0 || other.probes != 0 {
		t.Fatal(main, other)
	}
	if err := os.Remove(skill); err != nil {
		t.Fatal(err)
	}
	check("orphaned", main)
	if main.probes != 3 {
		t.Fatal("probed missing install")
	}
}
