package plugins

import (
	"testing"
)

func TestRestoreMappingAndRemoveNameIfUnowned(t *testing.T) {
	m := map[string]string{"tool": "cur", "other": "x"}
	out, ok := RestoreMapping(m, "tool", "cur", "prev", true)
	if !ok || out["tool"] != "prev" || m["tool"] != "cur" {
		t.Fatalf("restore value: out=%v ok=%v orig=%v", out, ok, m)
	}
	out, ok = RestoreMapping(m, "tool", "cur", "", false)
	_, exists := out["tool"]
	if !ok || exists || out["other"] != "x" {
		t.Fatalf("pop: out=%v ok=%v", out, ok)
	}
	out, ok = RestoreMapping(m, "tool", "stale", "prev", true)
	if ok || out["tool"] != "cur" {
		t.Fatalf("identity miss: out=%v ok=%v", out, ok)
	}

	a := NewPluginRegistration("tool", "demo", "p", nil)
	b := NewPluginRegistration("tool", "demo", "p2", nil)
	names := map[string]struct{}{"demo": {}, "keep": {}}
	// still owned by active a
	got := RemoveNameIfUnowned("tool", names, "demo", []*PluginRegistration{a})
	if _, ok := got["demo"]; !ok {
		t.Fatal("still owned")
	}
	a.Dispose()
	got = RemoveNameIfUnowned("tool", names, "demo", []*PluginRegistration{a, b})
	if _, ok := got["demo"]; !ok {
		t.Fatal("b still owns")
	}
	b.Dispose()
	got = RemoveNameIfUnowned("tool", names, "demo", []*PluginRegistration{a, b})
	if _, ok := got["demo"]; ok {
		t.Fatal("should drop")
	}
	if _, ok := got["keep"]; !ok {
		t.Fatal("keep")
	}
}

func TestDirectoryModuleNameScopeDigest(t *testing.T) {
	claims := map[string]string{}
	n1 := DirectoryModuleName("image_gen/openai", "openai", "/tmp/TESTONLY-home-a", claims)
	if n1 != "hermes_plugins.image_gen__openai" {
		t.Fatalf("%q", n1)
	}
	nSame := DirectoryModuleName("image_gen/openai", "openai", "/tmp/TESTONLY-home-a", claims)
	if nSame != n1 {
		t.Fatalf("same scope %q", nSame)
	}
	n2 := DirectoryModuleName("image_gen/openai", "openai", "/tmp/TESTONLY-home-b", claims)
	dig := ScopeKeyDigest("/tmp/TESTONLY-home-b")
	want := "hermes_plugins.image_gen__openai__home_" + dig
	if n2 != want {
		t.Fatalf("%q != %q", n2, want)
	}
	if ManifestSlug("disk-cleanup", "x") != "disk_cleanup" {
		t.Fatal(ManifestSlug("disk-cleanup", "x"))
	}
	if PolicyModuleName("entrypoint", "pkg.mod:register", "", "n", "s", nil) != "pkg.mod" {
		t.Fatal("entrypoint")
	}
	if PolicyModuleName("user", "", "k", "n", "/tmp/TESTONLY-home-a", claims) !=
		DirectoryModuleName("k", "n", "/tmp/TESTONLY-home-a", claims) {
		t.Fatal("fallback")
	}
	warn := AgentPluginDisabledWarning("TESTONLY-plug", "boom")
	if warn != "Agent Plugin 'TESTONLY-plug' disabled: boom" {
		t.Fatalf("%q", warn)
	}
}
