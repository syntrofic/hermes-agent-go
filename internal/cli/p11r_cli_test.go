package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginsListCatalogAndPinAnnotations(t *testing.T) {
	home := p11fHome(t)
	catDir := filepath.Join(home, "plugins", "testonly-cli-cat")
	pinDir := filepath.Join(home, "plugins", "testonly-cli-pin")
	for _, dir := range []string{catDir, pinDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(catDir, "plugin.yaml"), []byte(
		"name: testonly-cli-cat\nversion: \"1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pinDir, "plugin.yaml"), []byte(
		"name: testonly-cli-pin\nversion: \"1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	meta := `{
  "testonly-cli-cat": {
    "catalog": {"name": "testonly-cli-cat", "tier": "verified", "sha": "aabbccddeeff00112233445566778899aabbccdd"}
  },
  "testonly-cli-pin": {
    "pinned": true,
    "revision": "99887766554433221100ffeeddccbbaa99887766",
    "source": "https://example.invalid/TESTONLY/pin.git"
  }
}`
	if err := os.WriteFile(filepath.Join(home, "plugins", ".install-metadata.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	code, so, se := run("plugins", "list", "--json", "--no-bundled")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(so), &rows); err != nil {
		t.Fatalf("%v\n%s", err, so)
	}
	by := map[string]string{}
	for _, r := range rows {
		by[r["name"].(string)] = r["source"].(string)
	}
	if by["testonly-cli-cat"] != "catalog:verified@aabbccdd" {
		t.Fatalf("%#v", by)
	}
	if by["testonly-cli-pin"] != "git pinned@99887766" {
		t.Fatalf("%#v", by)
	}
	// show keeps discovery source (not list Source label).
	code, so, se = run("plugins", "show", "testonly-cli-cat")
	if code != 0 || se != "" {
		t.Fatalf("show exit %d stderr=%q", code, se)
	}
	if !strings.Contains(so, "Source: user") {
		t.Fatalf("show must keep discovery source: %q", so)
	}
	if strings.Contains(so, "catalog:verified") {
		t.Fatalf("show must not use list Source label: %q", so)
	}
}
