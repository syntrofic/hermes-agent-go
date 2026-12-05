package plugins

import (
	"strings"
	"testing"
)

func TestPluginRelativeSegmentsParity(t *testing.T) {
	segs, err := PluginRelativeSegments("endpoint")
	if err != nil || len(segs) != 1 || segs[0] != "endpoint" {
		t.Fatalf("%v %v", segs, err)
	}
	segs, err = PluginRelativeSegments("retry.policy")
	if err != nil || len(segs) != 2 {
		t.Fatalf("%v %v", segs, err)
	}
	_, err = PluginRelativeSegments(1)
	if err == nil || err.Error() != errPluginRelativeKeyType {
		t.Fatalf("%v", err)
	}
	for _, bad := range []any{"", "model.x", "plugins.x", "settings.x", "Security.x", "a/b", `a\b`, "bad..dot", "-bad"} {
		_, err := PluginRelativeSegments(bad)
		if err == nil || err.Error() != errPluginRelativeKey {
			t.Fatalf("%v -> %v", bad, err)
		}
	}
}

func TestNestedPluginValueAndMapping(t *testing.T) {
	root := map[string]any{
		"plugins": map[string]any{
			"entries": map[string]any{
				"demo": map[string]any{"settings": map[string]any{"endpoint": "TESTONLY-url"}},
			},
		},
	}
	got := NestedPluginValue(root, []string{"plugins", "entries", "demo", "settings", "endpoint"}, nil)
	if got != "TESTONLY-url" {
		t.Fatalf("%v", got)
	}
	if NestedPluginValue(root, []string{"plugins", "entries", "missing"}, "d") != "d" {
		t.Fatal("default")
	}
	m := NestedPluginMapping([]string{"a", "b"}, 42)
	inner := m["a"].(map[string]any)
	if inner["b"] != 42 {
		t.Fatalf("%v", m)
	}
	entry := PluginSettingsEntry(root, "demo")
	if entry == nil || entry["settings"] == nil {
		t.Fatalf("%v", entry)
	}
}

func TestValidatePluginStateKeyTypography(t *testing.T) {
	if ValidatePluginStateKey("ok") != "" {
		t.Fatal("ok")
	}
	if ValidatePluginStateKey("a.b:c") != "" {
		t.Fatal("colon")
	}
	for _, bad := range []any{"", "a..b", "../x", "has space", 1} {
		msg := ValidatePluginStateKey(bad)
		if msg != errPluginStateKey {
			t.Fatalf("%v -> %q", bad, msg)
		}
	}
	long := strings.Repeat("x", 129)
	if ValidatePluginStateKey(long) != errPluginStateKey {
		t.Fatal("long")
	}
	if PluginStateQuotaBytes != 10*1024*1024 {
		t.Fatal("quota")
	}
}

func TestPluginDataNamespaceNameParity(t *testing.T) {
	portable := PortableDataNamespace("demo")
	if PluginDataNamespaceName("demo", portable) != portable {
		t.Fatal("keep portable")
	}
	got := PluginDataNamespaceName("Team/QQBot", "")
	if got != PortableDataNamespace("Team/QQBot") {
		t.Fatalf("%q", got)
	}
}
