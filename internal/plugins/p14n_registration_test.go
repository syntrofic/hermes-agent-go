package plugins

import (
	"reflect"
	"testing"
)

func TestPluginRegistrationDisposeIdempotent(t *testing.T) {
	releases := 0
	forgets := 0
	r := NewPluginRegistration("tool", "demo", "TESTONLY-plug", func() {
		releases++
	}, WithOnDispose(func(*PluginRegistration) { forgets++ }), WithPersistent(true), WithHoldStream(true))
	if !r.Active() || !r.Persistent || !r.HoldStream {
		t.Fatalf("%+v", r)
	}
	r.Dispose()
	if r.Active() || releases != 1 || forgets != 1 {
		t.Fatalf("after first: active=%v releases=%d forgets=%d", r.Active(), releases, forgets)
	}
	r.Dispose()
	r.Dispose()
	if releases != 1 || forgets != 1 {
		t.Fatalf("idempotent: releases=%d forgets=%d", releases, forgets)
	}
	var nilReg *PluginRegistration
	nilReg.Dispose() // must not panic
	if nilReg.Active() {
		t.Fatal("nil active")
	}
}

func TestAbandonedLoadGuardTypography(t *testing.T) {
	got := AbandonedLoadIgnoredWarning("TESTONLY-plug", "register_tool")
	want := "Plugin 'TESTONLY-plug' called register_tool() after its load timed out; ignored"
	if got != want {
		t.Fatalf("%q", got)
	}
	if !ShouldIgnoreRegistrar(true) || ShouldIgnoreRegistrar(false) {
		t.Fatal("gate")
	}
	surface := []string{
		"register_tool", "helper", "subscribe", "on_unload", "register_hook",
		"register_tool", "manifest", "register_session_env",
	}
	gotNames := RegistrarGuardNames(surface)
	wantNames := []string{"on_unload", "register_hook", "register_session_env", "register_tool", "subscribe"}
	if !reflect.DeepEqual(gotNames, wantNames) {
		t.Fatalf("%v != %v", gotNames, wantNames)
	}
	if !IsRegistrarSurfaceName("register_x") || IsRegistrarSurfaceName("register") {
		t.Fatal("prefix")
	}
}
