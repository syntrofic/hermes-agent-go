package plugins

import (
	"strings"
	"testing"
)

func TestPluginNameOKParity(t *testing.T) {
	ok := []string{"a", "example-plugin", "a.b", "x9"}
	bad := []string{"", "A", "-x", "x-", "a--b", "a..b", strings.Repeat("a", 65)}
	for _, n := range ok {
		if !pluginNameOK(n) {
			t.Fatalf("want ok %q", n)
		}
	}
	for _, n := range bad {
		if pluginNameOK(n) {
			t.Fatalf("want reject %q", n)
		}
	}
}

func TestPortableManifestUnknownTopLevel(t *testing.T) {
	warns, fatal := portableManifestDiagnostics(map[string]any{
		"$schema": agentPluginSchemaV1,
		"name":    "example-plugin",
		"unknown": true,
	})
	if fatal != "" {
		t.Fatal(fatal)
	}
	want := "manifest: ignored unknown top-level field: unknown"
	found := false
	for _, w := range warns {
		if w == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("want %q in %v", want, warns)
	}
}

func TestPortableManifestBadName(t *testing.T) {
	_, fatal := portableManifestDiagnostics(map[string]any{
		"$schema": agentPluginSchemaV1,
		"name":    "Bad_Name",
	})
	if fatal != "plugin.json name does not satisfy v1 constraints" {
		t.Fatalf("got %q", fatal)
	}
}

func TestPortableManifestUnsupportedSchema(t *testing.T) {
	_, fatal := portableManifestDiagnostics(map[string]any{
		"$schema": "https://example.test/old.json",
		"name":    "example-plugin",
	})
	if !strings.Contains(fatal, "unsupported or missing Agent Plugins schema") {
		t.Fatalf("got %q", fatal)
	}
}

func TestPortableManifestNonObjectExtensions(t *testing.T) {
	warns, fatal := portableManifestDiagnostics(map[string]any{
		"$schema":    agentPluginSchemaV1,
		"name":       "example-plugin",
		"extensions": "ignored",
	})
	if fatal != "" {
		t.Fatal(fatal)
	}
	want := "manifest: ignored non-object extensions field"
	found := false
	for _, w := range warns {
		if w == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("want %q in %v", want, warns)
	}
}

func TestPortableManifestSoftWithoutSchema(t *testing.T) {
	_, fatal := portableManifestDiagnostics(map[string]any{
		"name": "soft-plugin",
	})
	if fatal != "" {
		t.Fatalf("soft must not require schema: %q", fatal)
	}
}

func TestPythonListQuoteUnknownKeys(t *testing.T) {
	if pythonListQuote([]string{"future_key"}) != "['future_key']" {
		t.Fatal(pythonListQuote([]string{"future_key"}))
	}
}
