package plugins_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func writeUserPlugin(t *testing.T, home, dirName, yamlBody string) string {
	t.Helper()
	dir := filepath.Join(home, "plugins", dirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(yamlBody), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeInstallMetadata(t *testing.T, home, body string) {
	t.Helper()
	root := filepath.Join(home, "plugins")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, ".install-metadata.json")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCatalogAnnotationFromNestedBlock(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	t.Setenv("PYTHONPATH", "")
	dir := writeUserPlugin(t, home, "testonly-cat", "name: testonly-cat\nversion: \"1\"\n")
	sha := "abcdef0123456789abcdef0123456789abcdef01"
	writeInstallMetadata(t, home, `{
  "testonly-cat": {
    "source": "https://example.invalid/TESTONLY/cat.git",
    "catalog": {"name": "testonly-cat", "tier": "verified", "sha": "`+sha+`", "pin": "`+sha+`", "repo": "https://example.invalid/TESTONLY/cat.git"}
  }
}`)
	meta := plugins.ReadInstallMetadata(home)
	root := plugins.UserPluginsDir(home)
	got := plugins.CatalogAnnotation(dir, root, meta)
	want := "catalog:verified@abcdef01"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	e := plugins.Entry{Name: "testonly-cat", Source: "user", Dir: dir, Key: "testonly-cat"}
	if label := plugins.SourceLabel(e, root, meta); label != want {
		t.Fatalf("SourceLabel %q", label)
	}
}

func TestCatalogAnnotationLegacyFieldsNoWrite(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	dir := writeUserPlugin(t, home, "testonly-legacy", "name: testonly-legacy\nversion: \"1\"\n")
	path := plugins.InstallMetadataPath(home)
	body := `{
  "testonly-legacy": {
    "catalog_name": "testonly-legacy",
    "catalog_tier": "official",
    "revision": "deadbeefcafebabe000000000000000000000001",
    "source": "https://example.invalid/TESTONLY/legacy.git"
  }
}`
	writeInstallMetadata(t, home, body)
	before, _ := os.ReadFile(path)
	meta := plugins.ReadInstallMetadata(home)
	root := plugins.UserPluginsDir(home)
	got := plugins.CatalogAnnotation(dir, root, meta)
	if got != "catalog:official@deadbeef" {
		t.Fatalf("%q", got)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("ReadInstallMetadata/CatalogAnnotation must not rewrite sidecar")
	}
}

func TestPinAnnotation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	writeUserPlugin(t, home, "testonly-pin", "name: testonly-pin\nversion: \"1\"\n")
	writeInstallMetadata(t, home, `{
  "testonly-pin": {
    "pinned": true,
    "revision": "1234567890abcdef1234567890abcdef12345678",
    "source": "https://example.invalid/TESTONLY/pin.git"
  }
}`)
	meta := plugins.ReadInstallMetadata(home)
	got := plugins.PinAnnotation("testonly-pin", meta)
	if got != "git pinned@12345678" {
		t.Fatalf("%q", got)
	}
	e := plugins.Entry{Name: "testonly-pin", Source: "git", Dir: filepath.Join(home, "plugins", "testonly-pin"), Key: "testonly-pin"}
	if label := plugins.SourceLabel(e, plugins.UserPluginsDir(home), meta); label != got {
		t.Fatalf("pin should win over source when no catalog: %q", label)
	}
}

func TestCatalogAnnotationBeatsPin(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	dir := writeUserPlugin(t, home, "testonly-both", "name: testonly-both\nversion: \"1\"\n")
	writeInstallMetadata(t, home, `{
  "testonly-both": {
    "pinned": true,
    "revision": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    "catalog": {"name": "testonly-both", "tier": "community", "sha": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}
  }
}`)
	meta := plugins.ReadInstallMetadata(home)
	e := plugins.Entry{Name: "testonly-both", Source: "user", Dir: dir, Key: "testonly-both"}
	if label := plugins.SourceLabel(e, plugins.UserPluginsDir(home), meta); label != "catalog:community@bbbbbbbb" {
		t.Fatalf("%q", label)
	}
}

func TestInstallMetadataSymlinkRefused(t *testing.T) {
	home := t.TempDir()
	outside := t.TempDir()
	esc := filepath.Join(outside, ".install-metadata.json")
	if err := os.WriteFile(esc, []byte(`{"evil":{"catalog_name":"evil","revision":"cccccccccccccccccccccccccccccccccccccccc"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(esc, plugins.InstallMetadataPath(home)); err != nil {
		t.Fatal(err)
	}
	meta := plugins.ReadInstallMetadata(home)
	if len(meta) != 0 {
		t.Fatalf("symlink sidecar must be refused: %#v", meta)
	}
}

func TestListJSONUsesCatalogSourceLabel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	t.Setenv("PYTHONPATH", "")
	writeUserPlugin(t, home, "testonly-listcat", "name: testonly-listcat\nversion: \"2\"\ndescription: cat\n")
	writeInstallMetadata(t, home, `{
  "testonly-listcat": {
    "catalog": {"name": "testonly-listcat", "tier": "verified", "sha": "feedfacefeedfacefeedfacefeedfacefeedface"}
  }
}`)
	all := plugins.DiscoverAll(home)
	meta := plugins.ReadInstallMetadata(home)
	root := plugins.UserPluginsDir(home)
	out := plugins.Format(all, plugins.ListOpts{JSON: true, NoBundled: true}, nil, nil, nil, root, meta)
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0]["source"] != "catalog:verified@feedface" {
		t.Fatalf("%#v", rows)
	}
	plain := plugins.Format(all, plugins.ListOpts{Plain: true, NoBundled: true}, nil, nil, nil, root, meta)
	if !strings.Contains(plain, "catalog:verified@feedface") {
		t.Fatalf("%q", plain)
	}
}

func TestInTreeHermesCatalogJSONIgnored(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	dir := writeUserPlugin(t, home, "testonly-forge", "name: testonly-forge\nversion: \"1\"\n")
	// Forged in-tree sidecar must not mint catalog: without installer record.
	if err := os.WriteFile(filepath.Join(dir, ".hermes-catalog.json"), []byte(
		`{"catalog_name":"forged","tier":"official","sha":"ffffffffffffffffffffffffffffffffffffffff"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	meta := plugins.ReadInstallMetadata(home)
	if ann := plugins.CatalogAnnotation(dir, plugins.UserPluginsDir(home), meta); ann != "" {
		t.Fatalf("forged tree sidecar must not annotate: %q", ann)
	}
}
