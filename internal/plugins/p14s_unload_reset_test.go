package plugins

import (
	"reflect"
	"testing"
)

func TestResolvePluginKeyVariants(t *testing.T) {
	if ResolvePluginKey("raw-id", "", "") != "raw-id" {
		t.Fatal("raw")
	}
	if ResolvePluginKey("", "gateway/x", "X") != "gateway/x" {
		t.Fatal("key")
	}
	if ResolvePluginKey("ignored", "", "only-name") != "only-name" {
		t.Fatal("name")
	}
	if ResolvePluginKeyFromLoaded("disk-cleanup", "Disk Cleanup") != "disk-cleanup" {
		t.Fatal("loaded")
	}
	if ResolvePluginKeyFromLoaded("", "Bare") != "Bare" {
		t.Fatal("loaded name")
	}
}

func TestPreledgerToolNamesAndCarryover(t *testing.T) {
	regs := []*PluginRegistration{
		NewPluginRegistration("tool", "ledger_tool", "p", nil),
		NewPluginRegistration("hook", "h", "p", nil),
		NewPluginRegistration("tool", "also", "p", nil),
	}
	ledger := LedgerToolNames(regs)
	if len(ledger) != 2 {
		t.Fatalf("%v", ledger)
	}
	names := []string{"ledger_tool", "zombie", "also", "preledger_only"}
	got := PreledgerToolNames(names, ledger)
	want := []string{"zombie", "preledger_only"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%v != %v", got, want)
	}
	if UnloadToolsRegistryUnavailableDebug("boom") != "unload: tools.registry unavailable: boom" {
		t.Fatal("unavailable")
	}
	if UnloadToolDeregisterFailedDebug("zombie", "nope") != "unload: tool deregister zombie failed: nope" {
		t.Fatal("deregister")
	}

	a := NewPluginRegistration("auth", "basic", "p", nil, WithPersistent(true))
	b := NewPluginRegistration("auth", "other", "p", nil, WithPersistent(true))
	carry := SelectPersistentCarryover([]*PluginRegistration{a}, []*PluginRegistration{a, b})
	if len(carry) != 2 || carry[0] != a || carry[1] != b {
		t.Fatalf("%v", carry)
	}
	clears := WouldClearAfterUnloadAll()
	if len(clears) < 10 || clears[0] != "_ownership_ledger" {
		t.Fatalf("%v", clears)
	}
}
