package plugins

import (
	"path/filepath"
	"testing"
)

func TestDropFallbackHooksDisposesGroup(t *testing.T) {
	dir := t.TempDir()
	srcFile := filepath.Join(dir, "TESTONLY-mem.py")
	src, ok := HookSourceKey("TESTONLY-mem", srcFile)
	if !ok {
		t.Fatal("source")
	}
	releases := 0
	h1 := NewPluginRegistration("hook", "pre_tool_call", "TESTONLY-mem", func() { releases++ })
	h2 := NewPluginRegistration("hook", "pre_tool_call", "TESTONLY-mem", func() { releases++ })
	other := NewPluginRegistration("hook", "other", "other", func() { releases++ })
	otherSrc, _ := HookSourceKey("other", filepath.Join(dir, "other.py"))
	mem := map[HookSource][]*PluginRegistration{
		src:      {h1, h2},
		otherSrc: {other},
	}

	mem, n := DropFallbackHooks(mem, nil)
	if n != 0 || !h1.Active() {
		t.Fatal("nil source no-op")
	}
	mem, n = DropFallbackHooks(mem, &src)
	if n != 2 || h1.Active() || h2.Active() || !other.Active() {
		t.Fatalf("n=%d active h1=%v h2=%v other=%v", n, h1.Active(), h2.Active(), other.Active())
	}
	if _, ok := mem[src]; ok || len(mem[otherSrc]) != 1 {
		t.Fatalf("%v", mem)
	}
	if releases != 2 {
		t.Fatalf("releases=%d", releases)
	}
}

func TestMemoryHookOwnedAndInertHandle(t *testing.T) {
	dir := t.TempDir()
	srcFile := filepath.Join(dir, "plug.py")
	src, ok := HookSourceKey("TESTONLY-plug", srcFile)
	if !ok {
		t.Fatal("src")
	}
	loaded := []LoadedHookFixture{
		{Name: "TESTONLY-plug", ModuleFile: srcFile, Enabled: true},
	}
	if !MemoryHookSourceOwned(src, loaded) {
		t.Fatal("owned")
	}
	loaded[0].Enabled = false
	if MemoryHookSourceOwned(src, loaded) {
		t.Fatal("disabled")
	}
	inert := NewInertFallbackHandle("pre_tool_call", "TESTONLY-plug")
	mem := AppendFallbackHook(nil, src, inert)
	if len(mem[src]) != 1 {
		t.Fatal("append")
	}
}

func TestUnloadTargetKeysAndDisposeOrder(t *testing.T) {
	order := []string{}
	a := NewPluginRegistration("tool", "a", "plug-a", func() { order = append(order, "a") })
	b := NewPluginRegistration("tool", "b", "plug-a", func() { order = append(order, "b") })
	p := NewPluginRegistration("auth", "basic", "plug-a", func() { order = append(order, "p") }, WithPersistent(true))
	c := NewPluginRegistration("tool", "c", "other", func() { order = append(order, "c") })

	keys := UnloadTargetKeys("plug-a",
		map[string]struct{}{"plug-a": {}},
		map[string]string{"plug-a": "A", "other": "O"})
	if len(keys) != 1 {
		t.Fatalf("%v", keys)
	}
	// by name
	keys = UnloadTargetKeys("A", nil, map[string]string{"plug-a": "A", "plug-a2": "A"})
	if len(keys) != 2 {
		t.Fatalf("%v", keys)
	}

	target := map[string]struct{}{"plug-a": {}}
	regs := CollectTargetedUnloadRegistrations(
		[]*PluginRegistration{a, b, c},
		map[string][]*PluginRegistration{"plug-a": {a, b, p}},
		target,
	)
	if len(regs) != 3 { // a,b from order + p persistent
		t.Fatalf("%d regs", len(regs))
	}
	DisposeRegistrations(regs)
	// reverse: p, b, a (p appended last in collect after a,b)
	if len(order) != 3 || order[0] != "p" || order[1] != "b" || order[2] != "a" {
		t.Fatalf("order %v", order)
	}
	warn := FailedUnloadRegistrationWarning("TESTONLY-plug", "demo", "boom")
	if warn != "Failed to unload plugin registration TESTONLY-plug/demo: boom" {
		t.Fatalf("%q", warn)
	}
}
