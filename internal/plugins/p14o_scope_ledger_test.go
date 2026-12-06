package plugins

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHermesHomeKeyResolveAndCache(t *testing.T) {
	ResetHermesHomeKeyCache()
	t.Cleanup(ResetHermesHomeKeyCache)

	dir := t.TempDir()
	k1 := HermesHomeKey(dir)
	k2 := HermesHomeKey(dir)
	if k1 == "" || k1 != k2 {
		t.Fatalf("%q %q", k1, k2)
	}
	abs, _ := filepath.Abs(dir)
	if k1 != abs && k1 != filepath.Clean(abs) {
		// EvalSymlinks may differ; ensure under temp
		if !filepath.IsAbs(k1) {
			t.Fatalf("not abs: %q", k1)
		}
	}

	missing := filepath.Join(dir, "TESTONLY-missing-profile")
	m1 := HermesHomeKey(missing)
	m2 := HermesHomeKey(missing)
	if m1 == "" || m1 != m2 {
		t.Fatalf("missing %q %q", m1, m2)
	}
	// create then key should resolve existing (cache miss on different raw is fine)
	if err := os.Mkdir(missing, 0o755); err != nil {
		t.Fatal(err)
	}
	ResetHermesHomeKeyCache()
	existed := HermesHomeKey(missing)
	if existed == "" || !filepath.IsAbs(existed) {
		t.Fatalf("%q", existed)
	}
}

func TestForgetRegistrationsAndEvict(t *testing.T) {
	a := NewPluginRegistration("tool", "a", "plug-a", nil)
	b := NewPluginRegistration("tool", "b", "plug-b", nil, WithPersistent(true))
	c := NewPluginRegistration("auth", "basic", "TESTONLY-plug", nil, WithPersistent(true))
	order := []*PluginRegistration{a, b, c}
	ownership := map[string][]*PluginRegistration{
		"plug-a": {a},
		"plug-b": {b},
		"TESTONLY-plug": {c},
	}
	extra := map[string][]*PluginRegistration{"mem": {a}}

	order, ownership, extra = ForgetRegistrations(order, ownership, extra, []*PluginRegistration{a})
	if len(order) != 2 || ownership["plug-a"] != nil || len(extra) != 0 {
		t.Fatalf("order=%v ownership=%v extra=%v", order, ownership, extra)
	}
	if !b.Active() || !c.Active() {
		t.Fatal("forget must not dispose")
	}

	active := ActivePersistent(ownership)
	if len(active) != 2 {
		t.Fatalf("%v", active)
	}
	parked := []*PluginRegistration{c, NewPluginRegistration("auth", "gone", "old", nil, WithPersistent(true))}
	// mark gone active
	stale := EvictStalePersistent(parked, active)
	if len(stale) != 1 || stale[0].Key != "gone" {
		t.Fatalf("%v", stale)
	}
	line := EvictPersistentInfoLine("auth", "basic", "TESTONLY-plug")
	want := "Evicting persistent registration auth/basic: plugin 'TESTONLY-plug' no longer supplies it after re-discovery"
	if line != want {
		t.Fatalf("%q", line)
	}

	list := []*PluginRegistration{a, b, a}
	list, ok := RemoveIdentityLast(list, a)
	if !ok || len(list) != 2 || list[1] != b {
		t.Fatalf("%v ok=%v", list, ok)
	}
}

func TestLoadErrorTextAndDistName(t *testing.T) {
	if LoadErrorText("boom", false, nil) != "boom" {
		t.Fatal("plain")
	}
	if LoadErrorText("", true, nil) != "SystemExit(None) raised during import/register()" {
		t.Fatal(LoadErrorText("", true, nil))
	}
	if LoadErrorText("", true, 0) != "SystemExit(0) raised during import/register()" {
		t.Fatal(LoadErrorText("", true, 0))
	}
	if LoadErrorText("", true, "bye") != "SystemExit('bye') raised during import/register()" {
		t.Fatal(LoadErrorText("", true, "bye"))
	}
	if DistName("foo>=1.3") != "foo" || DistName("bar[extra]<2") != "bar" || DistName("baz!") != "baz" {
		t.Fatal("dist")
	}
	if DistName("  qux~=1 ") != "" || DistName("") != "" {
		t.Fatal("empty dist")
	}
	if ManifestKeyFromParts("", "X") != "X" || ManifestKeyFromParts("k", "X") != "k" {
		t.Fatal("manifest alias")
	}
}
