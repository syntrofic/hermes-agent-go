package plugins

import (
	"strings"
	"testing"
)

func TestForbiddenKeyReasonAndFirst(t *testing.T) {
	if ForbiddenKeyReason("granted_capabilities") != "reserved" {
		t.Fatal("reserved")
	}
	if ForbiddenKeyReason("allow_tool_override") != "reserved" {
		t.Fatal("allow_")
	}
	if ForbiddenKeyReason("api_key") != "secret" {
		t.Fatal("secret shape")
	}
	if ForbiddenKeyReason("endpoint") != "" {
		t.Fatal("ok")
	}
	seed := map[string]any{
		"retry": map[string]any{"api_token": "x"},
	}
	kp, reason := FirstForbiddenKey(seed, "")
	if kp != "retry.api_token" || reason != "secret" {
		t.Fatalf("%q %q", kp, reason)
	}
}

func TestValidateConfigSeedTypography(t *testing.T) {
	_, err := ValidateConfigSeed("demo", []any{1})
	if err == nil || !strings.Contains(err.Error(), "must be a mapping") {
		t.Fatalf("%v", err)
	}
	_, err = ValidateConfigSeed("demo", map[string]any{"granted_capabilities": []any{"x"}})
	if err == nil || !strings.Contains(err.Error(), "reserved key") || !strings.Contains(err.Error(), "cannot pre-grant") {
		t.Fatalf("%v", err)
	}
	_, err = ValidateConfigSeed("demo", map[string]any{"nested": map[string]any{"password": "x"}})
	if err == nil || !strings.Contains(err.Error(), "secret-shaped key") || !strings.Contains(err.Error(), "secrets never travel") {
		t.Fatalf("%v", err)
	}
	got, err := ValidateConfigSeed("demo", map[string]any{"endpoint": "https://example.invalid"})
	if err != nil || got["endpoint"] != "https://example.invalid" {
		t.Fatalf("%v %v", got, err)
	}
}

func TestParsePackParity(t *testing.T) {
	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	text := "name: TESTONLY-pack\n" +
		"plugins:\n" +
		"  - name: demo\n" +
		"    ref: " + sha + "\n" +
		"  - repo: owner/repo\n" +
		"    subdir: plugins/x\n" +
		"    ref: " + strings.ToUpper(sha) + "\n" +
		"config:\n" +
		"  demo:\n" +
		"    endpoint: https://example.invalid\n" +
		"skills:\n" +
		"  - skill-a\n"
	pack, err := ParsePack(text, "TESTONLY.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if pack.Name != "TESTONLY-pack" || len(pack.Plugins) != 2 {
		t.Fatalf("%+v", pack)
	}
	if pack.Plugins[0].Ref != sha || pack.Plugins[1].Ref != sha {
		t.Fatalf("refs lowercased: %+v", pack.Plugins)
	}
	if pack.Plugins[1].Display() != "owner/repo/plugins/x" {
		t.Fatalf("%q", pack.Plugins[1].Display())
	}
	if pack.Plugins[1].InstallIdentifier() != "owner/repo/plugins/x" {
		t.Fatalf("%q", pack.Plugins[1].InstallIdentifier())
	}
	if pack.Config["demo"]["endpoint"] != "https://example.invalid" {
		t.Fatalf("%v", pack.Config)
	}
	if len(pack.Skills) != 1 || pack.Skills[0] != "skill-a" {
		t.Fatalf("%v", pack.Skills)
	}

	_, err = ParsePack("name: x\nplugins: []\n", "empty")
	if err == nil || !strings.Contains(err.Error(), "non-empty 'plugins' list") {
		t.Fatalf("%v", err)
	}
	_, err = ParsePack("name: x\nplugins:\n  - name: a\n    ref: main\n", "tag")
	if err == nil || !strings.Contains(err.Error(), "exact 40-character commit SHAs") {
		t.Fatalf("%v", err)
	}
}

func TestRefuseNonHTTPSPackURL(t *testing.T) {
	if err := RefuseNonHTTPSPackURL("http://example.invalid/p.yaml"); err == nil || !strings.Contains(err.Error(), "https://") {
		t.Fatalf("%v", err)
	}
	if err := RefuseNonHTTPSPackURL("file:///tmp/x"); err == nil {
		t.Fatal("file")
	}
	if err := RefuseNonHTTPSPackURL("/tmp/local.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := RefuseNonHTTPSPackURL("https://example.invalid/p.yaml"); err != nil {
		t.Fatal(err)
	}
}

func TestStripForbiddenKeys(t *testing.T) {
	got := StripForbiddenKeys(map[string]any{
		"endpoint": "ok",
		"api_key":  "no",
		"nested":   map[string]any{"allow_x": true, "n": 1},
	}).(map[string]any)
	if _, ok := got["api_key"]; ok {
		t.Fatal("stripped secret key name")
	}
	nested := got["nested"].(map[string]any)
	if _, ok := nested["allow_x"]; ok {
		t.Fatal("stripped allow_")
	}
	if nested["n"] != 1 {
		t.Fatalf("%v", nested)
	}
}
