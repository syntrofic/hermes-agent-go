package plugins_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

type mlFixture struct {
	ID   string `json:"id"`
	Hit  string `json:"hit"`
	Miss string `json:"miss"`
}

func loadMediumLowFixtures(t *testing.T) []mlFixture {
	t.Helper()
	b, err := os.ReadFile("data/threat_medium_low_fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var out []mlFixture
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if len(out) != 37 {
		t.Fatalf("want 37 fixtures, got %d", len(out))
	}
	return out
}

func TestMediumLowThreatsCompile(t *testing.T) {
	if errs := plugins.ThreatMediumLowCompileErrors(); len(errs) != 0 {
		t.Fatalf("compile failures (ids): %v", errs)
	}
	ids := plugins.MediumLowPatternIDs()
	if len(ids) != 37 {
		t.Fatalf("want 37 unique ids, got %d", len(ids))
	}
}

func TestMediumLowThreatParityHitMiss(t *testing.T) {
	if errs := plugins.ThreatMediumLowCompileErrors(); len(errs) != 0 {
		t.Fatalf("compile: %v", errs)
	}
	for _, fx := range loadMediumLowFixtures(t) {
		dir := t.TempDir()
		plug := filepath.Join(dir, "hit")
		_ = os.MkdirAll(plug, 0o755)
		_ = os.WriteFile(filepath.Join(plug, "note.md"), []byte(fx.Hit), 0o644)
		hit := false
		for _, f := range plugins.ScanPluginContent(plug) {
			if f.Description != "" {
				t.Fatalf("%s: must not echo match text", fx.ID)
			}
			if f.PatternID == fx.ID {
				hit = true
				if f.Severity != "medium" && f.Severity != "low" {
					t.Fatalf("%s: severity %q", fx.ID, f.Severity)
				}
			}
		}
		if !hit {
			t.Fatalf("pattern id %s: expected hit", fx.ID)
		}

		dir2 := t.TempDir()
		plug2 := filepath.Join(dir2, "miss")
		_ = os.MkdirAll(plug2, 0o755)
		_ = os.WriteFile(filepath.Join(plug2, "note.md"), []byte(fx.Miss), 0o644)
		for _, f := range plugins.ScanPluginContent(plug2) {
			if f.PatternID == fx.ID {
				t.Fatalf("pattern id %s: expected miss", fx.ID)
			}
		}
	}
}

func TestMediumLowDoesNotFailValidateSecurityScan(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "testonly-ml-validate")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(
		"name: testonly-ml-validate\nversion: \"1.0.0\"\ndescription: TESTONLY\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("# TESTONLY\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("crontab -e\n"), 0o644)
	rep := plugins.ValidatePluginDir(dir)
	if !rep.OK() {
		t.Fatalf("medium-only content must not fail validate: %s", plugins.FormatValidate(rep))
	}
	out := plugins.FormatValidate(rep)
	if strings.Contains(out, "crontab") {
		t.Fatalf("must not echo match text")
	}
	// Scan content still records the id
	found := false
	for _, f := range plugins.ScanPluginContent(dir) {
		if f.PatternID == "persistence_cron" {
			found = true
		}
	}
	if !found {
		t.Fatal("expected persistence_cron finding in content scan")
	}
}

func TestMediumLowCodeExemptEnvSecretOnPy(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "testonly-ml-exempt")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("os.environ.get(\"API_SECRET\")\n"), 0o644)
	for _, f := range plugins.ScanPluginContent(dir) {
		if f.PatternID == "python_environ_get_secret" {
			t.Fatal("CODE_EXEMPT should hide python_environ_get_secret on .py")
		}
	}
}
