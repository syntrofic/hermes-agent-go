package plugins_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
	"github.com/syntrofic/hermes-agent-go/internal/version"
)

func testonlyCatalogYAMLWithRequires(name, desc, requires string, tools ...string) string {
	body := testonlyCatalogYAML(name, desc, tools...)
	if requires != "" {
		body += "requires_hermes: \"" + requires + "\"\n"
	}
	return body
}

func TestSearchNeedsNewerHermesJSONNullWhenSatisfied(t *testing.T) {
	dir := t.TempDir()
	writeCatalogEntry(t, dir, "testonly-ok.yaml",
		testonlyCatalogYAMLWithRequires("testonly-ok", "ok", ">=0.23.6", "testonly_tool"))
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	out := plugins.FormatSearch("testonly-ok", true)
	var env plugins.SearchJSON
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatal(err)
	}
	if len(env.Results) != 1 || env.Results[0].NeedsNewerHermes != nil {
		t.Fatalf("%#v", env.Results)
	}
	// Raw JSON must use null, not false.
	if !strings.Contains(out, `"needs_newer_hermes": null`) {
		t.Fatalf("want JSON null: %s", out)
	}
}

func TestSearchNeedsNewerHermesJSONStringWhenHeld(t *testing.T) {
	dir := t.TempDir()
	writeCatalogEntry(t, dir, "testonly-held.yaml",
		testonlyCatalogYAMLWithRequires("testonly-held", "held", ">=99.0.0", "testonly_tool"))
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	out := plugins.FormatSearch("testonly-held", true)
	var env plugins.SearchJSON
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatal(err)
	}
	if len(env.Results) != 1 {
		t.Fatalf("%#v", env)
	}
	want := "testonly-held needs Hermes >=99.0.0; this is " + version.Version + "."
	got, ok := env.Results[0].NeedsNewerHermes.(string)
	if !ok || got != want {
		t.Fatalf("got %#v want %q", env.Results[0].NeedsNewerHermes, want)
	}
}

func TestSearchNeedsNewerHermesTextSubtitle(t *testing.T) {
	dir := t.TempDir()
	writeCatalogEntry(t, dir, "testonly-held.yaml",
		testonlyCatalogYAMLWithRequires("testonly-held", "held", ">=99.0.0", "testonly_tool"))
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	out := plugins.FormatSearch("", false)
	if !strings.Contains(out, "testonly-held\nneeds Hermes >=99.0.0") {
		t.Fatalf("want subtitle typography: %q", out)
	}
}

func TestSearchNeedsNewerDoesNotWrite(t *testing.T) {
	dir := t.TempDir()
	writeCatalogEntry(t, dir, "testonly-held.yaml",
		testonlyCatalogYAMLWithRequires("testonly-held", "held", ">0.23.6", "testonly_tool"))
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	before, _ := listNames(dir)
	_ = plugins.FormatSearch("held", true)
	_ = plugins.FormatSearch("held", false)
	after, _ := listNames(dir)
	if before != after {
		t.Fatalf("catalog dir mutated: %v -> %v", before, after)
	}
}

func listNames(dir string) (string, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	return strings.Join(names, ","), nil
}
