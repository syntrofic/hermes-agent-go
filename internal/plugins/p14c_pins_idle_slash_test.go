package plugins

import (
	"strings"
	"testing"
)

func TestCatalogPinsBehindAndReportLines(t *testing.T) {
	shaOld := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	shaNew := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	rows := map[string]map[string]any{
		"testonly-behind": {
			"catalog": map[string]any{"name": "TESTONLY-plug", "sha": shaOld, "pin": ""},
			"pinned":  false,
		},
		"testonly-current": {
			"catalog": map[string]any{"name": "TESTONLY-plug", "sha": shaNew, "pin": ""},
		},
		"testonly-held": {
			"pinned":  true,
			"catalog": map[string]any{"name": "TESTONLY-plug", "sha": shaOld},
		},
		"testonly-nocat": {"source": "git"},
		"testonly-z": {
			"catalog": map[string]any{"name": "TESTONLY-other", "sha": shaOld, "pin": ""},
		},
	}
	pins := map[string]string{
		"TESTONLY-plug":  shaNew,
		"TESTONLY-other": shaNew,
	}
	got := CatalogPinsBehind(rows, pins)
	if len(got) != 2 || got[0] != "testonly-behind" || got[1] != "testonly-z" {
		t.Fatalf("%v", got)
	}
	lines := ReportCatalogUpdatesLines("this profile", got)
	if len(lines) != 2 || !strings.Contains(lines[0], "2 plugin update(s)") {
		t.Fatalf("%v", lines)
	}
	if !strings.Contains(lines[0], "testonly-behind, testonly-z") {
		t.Fatalf("%v", lines)
	}
	if !strings.Contains(lines[1], "hermes plugins update") {
		t.Fatalf("%v", lines)
	}
	if ReportCatalogUpdatesLines("x", nil) != nil {
		t.Fatal("empty")
	}
}

func TestIdleTaskStateNextDueAndList(t *testing.T) {
	if IdleTaskNameValid("ok-task") != true || IdleTaskNameValid("Bad") {
		t.Fatal("name")
	}
	err := IdleTaskNameError("testonly-p", "Bad Name")
	if !strings.Contains(err, "must match") || !strings.Contains(err, "'Bad Name'") {
		t.Fatalf("%q", err)
	}
	if !strings.Contains(IdleTaskFirstRunError("p", "t"), "('defer', 'immediate')") {
		t.Fatal("first_run")
	}
	v, floored := NormalizeIdleInterval(0.5)
	if v != 1.0 || !floored {
		t.Fatalf("%v %v", v, floored)
	}

	st := ParseIdleStateJSON(`{
		"last_run_at": "2020-01-01T00:00:00+00:00",
		"interval_hours": 1.5,
		"run_count": 2,
		"paused": false,
		"last_status": "ok"
	}`, "testonly-p", "curate")
	next := NextDueISO(st)
	if next != "2020-01-01T01:30:00+00:00" {
		t.Fatalf("next %q", next)
	}
	line := FormatIdleTaskListLine(st)
	wantPrefix := "testonly-p:curate  ok  runs=2  last=2020-01-01T00:00:00+00:00  next=2020-01-01T01:30:00+00:00"
	if line != wantPrefix {
		t.Fatalf("%q", line)
	}

	naive := MergeIdleState("p", "t", map[string]any{
		"last_run_at": "2020-01-01T00:00:00", "interval_hours": 2,
	})
	if NextDueISO(naive) != "2020-01-01T02:00:00" {
		t.Fatalf("%q", NextDueISO(naive))
	}
	if NextDueISO(BaseIdleState("p", "t")) != "" {
		t.Fatal("empty next")
	}
	if IdleTasksNoneSeeded() == "" || IdleTasksPauseNeedsPlugin() == "" {
		t.Fatal("msgs")
	}
	nf := IdleTasksNotFound("task-a", "plug-a")
	if !strings.Contains(nf, "'task-a'") || !strings.Contains(nf, "'plug-a'") {
		t.Fatalf("%q", nf)
	}
	if IdleTasksPausedResumed("p", "t", true) != "p:t paused" {
		t.Fatal("paused")
	}
}

func TestPluginsSlashReadonly(t *testing.T) {
	u := PluginsSlashReadonly([]string{"update", "x"}, false, 24)
	if len(u) != 1 || u[0] != PluginsSlashUpdateUsage() {
		t.Fatalf("%v", u)
	}
	if PluginsSlashReadonly([]string{"update"}, false, 24) != nil {
		t.Fatal("bare update leftover")
	}
	bad := PluginsSlashReadonly([]string{"auto-update", "maybe"}, false, 24)
	if len(bad) != 1 || bad[0] != PluginsSlashAutoUpdateUsage() {
		t.Fatalf("%v", bad)
	}
	if PluginsSlashReadonly([]string{"auto-update", "on"}, false, 24) != nil {
		t.Fatal("on writes leftover")
	}
	got := PluginsSlashReadonly([]string{"auto-update"}, true, 24)
	if len(got) != 1 || got[0] != PluginsSlashAutoUpdateStateLine(true, 24) {
		t.Fatalf("%v", got)
	}
}
