package plugins

import (
	"strings"
	"testing"
)

func TestBuildAuxiliaryTaskEntryValidation(t *testing.T) {
	me := "TESTONLY-me"
	owner := "testonly-owner"

	_, err := BuildAuxiliaryTaskEntry(me, owner, nil, "N", "d", nil, nil, nil)
	if err != "Plugin 'TESTONLY-me' tried to register auxiliary task with invalid key None" {
		t.Fatalf("nil key: %q", err)
	}
	_, err = BuildAuxiliaryTaskEntry(me, owner, "", "N", "d", nil, nil, nil)
	if err != "Plugin 'TESTONLY-me' tried to register auxiliary task with invalid key ''" {
		t.Fatalf("empty: %q", err)
	}
	_, err = BuildAuxiliaryTaskEntry(me, owner, 12, "N", "d", nil, nil, nil)
	if err != "Plugin 'TESTONLY-me' tried to register auxiliary task with invalid key 12" {
		t.Fatalf("int: %q", err)
	}
	_, err = BuildAuxiliaryTaskEntry(me, owner, "bad-key!", "N", "d", nil, nil, nil)
	want := "Plugin 'TESTONLY-me' auxiliary task key 'bad-key!' must contain only alphanumeric characters and underscores"
	if err != want {
		t.Fatalf("alnum: %q", err)
	}
	_, err = BuildAuxiliaryTaskEntry(me, owner, "vision", "N", "d", nil, nil, nil)
	if !strings.Contains(err, "reserved for a built-in task") ||
		!strings.Contains(err, "TESTONLY-me_vision") {
		t.Fatalf("builtin: %q", err)
	}

	reg := map[string]map[string]any{
		"foo_bar": {"plugin": "other-plugin"},
	}
	_, err = BuildAuxiliaryTaskEntry(me, owner, "foo_bar", "N", "d", nil, nil, reg)
	want = "Plugin 'TESTONLY-me' cannot register auxiliary task 'foo_bar' — already registered by plugin 'other-plugin'"
	if err != want {
		t.Fatalf("taken: %q", err)
	}

	// same owner re-register allowed
	reg = map[string]map[string]any{"foo_bar": {"plugin": owner}}
	entry, err := BuildAuxiliaryTaskEntry(me, owner, "foo_bar", "Foo", "desc", nil, nil, reg)
	if err != "" {
		t.Fatalf("rereg: %q", err)
	}
	if entry.Key != "foo_bar" || entry.Plugin != owner || entry.InheritFrom != nil {
		t.Fatalf("%+v", entry)
	}
	if entry.Defaults["provider"] != "auto" || entry.Defaults["timeout"] != 60 {
		t.Fatalf("defaults %+v", entry.Defaults)
	}
	// secret-shaped keys stay in map but tests only assert presence shape
	if _, ok := entry.Defaults["api_key"]; !ok {
		t.Fatal("api_key key missing from defaults schema")
	}

	// bad inherit_from cleared
	entry, err = BuildAuxiliaryTaskEntry(me, owner, "my_task", "N", "d", nil, "no_such_base", nil)
	if err != "" || !entry.InheritIgnored || entry.InheritFrom != nil {
		t.Fatalf("bad inherit: err=%q entry=%+v", err, entry)
	}
	// self-ref cleared
	entry, err = BuildAuxiliaryTaskEntry(me, owner, "my_task", "N", "d", nil, "my_task", nil)
	if err != "" || !entry.InheritIgnored {
		t.Fatalf("self: %+v err=%q", entry, err)
	}
	// good inherit from core block — defaults are overrides only
	entry, err = BuildAuxiliaryTaskEntry(me, owner, "my_task", "N", "d",
		map[string]any{"timeout": 30}, "curator", nil)
	if err != "" || entry.InheritFrom != "curator" {
		t.Fatalf("core inherit: %+v err=%q", entry, err)
	}
	if entry.Defaults["timeout"] != 30 {
		t.Fatalf("override defaults %+v", entry.Defaults)
	}
	if _, ok := entry.Defaults["provider"]; ok {
		t.Fatalf("inherit path should not seed provider: %+v", entry.Defaults)
	}
}
