package skills

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOfficialSourceReadsOnlyUnderSkillRoot(t *testing.T) {
	d := t.TempDir()
	root := filepath.Join(d, "optional")
	t.Setenv("HERMES_OPTIONAL_SKILLS", root)
	sample := filepath.Join(root, "sample")
	out := filepath.Join(d, "other")
	for _, dir := range []string{sample, out} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		text := "---\nname: " + filepath.Base(dir) + "\nmetadata:\n  hermes:\n    tags: [locale]\n---\n"
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(out, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(out, "SKILL.md"), filepath.Join(sample, "readme")); err != nil {
		t.Fatal(err)
	}
	src := OfficialSource{}
	for _, id := range []string{"official/../other", "official/alias", "official/../../directory/sample", "https://example.test/sample", "official//sample"} {
		if src.Inspect(id) != nil || src.Fetch(id) != nil {
			t.Errorf("accepted %q", id)
		}
	}
	bundle := src.Fetch("official/sample")
	if bundle == nil || len(bundle.Files) != 1 || bundle.Files["SKILL.md"] == "" {
		t.Fatalf("invalid sample: %#v", bundle)
	}
	if matches := src.Search("locale", 5); len(matches) != 1 || matches[0].Name != "sample" {
		t.Fatalf("tags: %+v", matches)
	}
}

func TestProfileHubRejectsEscapingWrites(t *testing.T) {
	outside := t.TempDir()
	other := filepath.Join(outside, "existing")
	if err := os.WriteFile(other, []byte("retained"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"skills", "skills/.hub", "skills/.hub/lock.json", "skills/.hub/quarantine"} {
		profile := t.TempDir()
		path := filepath.Join(profile, sub)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, path); err != nil {
			t.Fatal(err)
		}
		hub := HubForProfile(profile)
		if err := hub.Ensure(); err == nil {
			t.Errorf("symlink %q accepted", path)
		}
	}
	HubForProfile(t.TempDir()).DiscardQuarantine(other)
	if data, err := os.ReadFile(other); err != nil || string(data) != "retained" {
		t.Fatalf("foreign quarantine was touched: %v", err)
	}
}
