package plugins

import (
	"strings"
	"testing"
)

func TestBuildIdleTaskSpecValidation(t *testing.T) {
	spec, err := BuildIdleTaskSpec("testonly-p", "curate", 0.5, 2.0, "defer")
	if err != nil {
		t.Fatal(err)
	}
	if spec.IntervalHours != 1.0 || spec.MinIdleHours != 2.0 || spec.FirstRun != "defer" {
		t.Fatalf("%+v", spec)
	}
	if IdleTaskRegistryKey(spec.PluginID, spec.Name) != "testonly-p:curate" {
		t.Fatal("key")
	}
	if IdleTaskStateRelPath("curate") != "idle-tasks/curate.json" {
		t.Fatalf("%q", IdleTaskStateRelPath("curate"))
	}
	if IdleTaskLockRelPath("curate") != "idle-tasks/.curate.lock" {
		t.Fatalf("%q", IdleTaskLockRelPath("curate"))
	}

	_, err = BuildIdleTaskSpec("p", "Bad", 1, 1, "defer")
	if err == nil || !strings.Contains(err.Error(), "must match") {
		t.Fatalf("%v", err)
	}
	_, err = BuildIdleTaskSpec("p", "ok", 1, 1, "later")
	if err == nil || !strings.Contains(err.Error(), "('defer', 'immediate')") {
		t.Fatalf("%v", err)
	}
	_, err = BuildIdleTaskSpec("p", "ok", "x", 1, "defer")
	if err == nil || !strings.Contains(err.Error(), "must be numbers") {
		t.Fatalf("%v", err)
	}
	_, err = BuildIdleTaskSpec("p", "ok", "NaN", 1, "defer")
	if err == nil || !strings.Contains(err.Error(), "must be finite") {
		// ParseFloat("NaN") succeeds as NaN
		t.Fatalf("%v", err)
	}
	spec, err = BuildIdleTaskSpec("p", "ok", 2, -3, "immediate")
	if err != nil || spec.MinIdleHours != 0 || spec.FirstRun != "immediate" {
		t.Fatalf("%+v %v", spec, err)
	}
}

func TestIdleTaskRunSummaryAndErrorBoundary(t *testing.T) {
	r := NewIdleTaskRun("curate", 7200, "", 0)
	if r.Name != "curate" || r.LastRunAt != "" || r.RunCount != 0 {
		t.Fatalf("%+v", r)
	}
	if TruncateIdleSummary("  hi  ") != "hi" {
		t.Fatal("trim")
	}
	long := strings.Repeat("a", 2001)
	if len(TruncateIdleSummary(long)) != 2000 {
		t.Fatal("cap")
	}
	st, err := FormatIdleTaskErrorBoundary("ValueError", "TESTONLY boom")
	if st != "error" || err != "ValueError: TESTONLY boom" {
		t.Fatalf("%q %q", st, err)
	}
	big := strings.Repeat("x", 600)
	_, err = FormatIdleTaskErrorBoundary("E", big)
	if len(err) != 500 {
		t.Fatalf("%d", len(err))
	}
}

func TestPluginsUpdateFlagsAndAutoUpdateCLI(t *testing.T) {
	if !strings.Contains(PluginsUpdateYesWithNameError(), "--yes only applies") {
		t.Fatal("yes")
	}
	if !strings.Contains(PluginsUpdateForceWithoutNameError(), "--force applies to one named") {
		t.Fatal("force")
	}
	if UnknownPluginsActionError("TESTONLY-x") != "Unknown plugins action: TESTONLY-x" {
		t.Fatal("unknown")
	}
	if PluginsAutoUpdateCadence(0) != "the gateway's check is off: plugins.auto_update_check_hours is 0" {
		t.Fatal("off cadence")
	}
	got := PluginsAutoUpdateCLILine(true, 24)
	want := "Plugin auto-update: on (checked every 24h by the gateway; updates load in new sessions)"
	if got != want {
		t.Fatalf("%q", got)
	}
	if !PluginsSlashAutoUpdateAliases("autoupdate") || !PluginsSlashAutoUpdateAliases("auto-update") {
		t.Fatal("alias")
	}
	// slash readonly accepts autoupdate
	lines := PluginsSlashReadonly([]string{"autoupdate"}, false, 12)
	if len(lines) != 1 || !strings.Contains(lines[0], "Plugin auto-update: off") {
		t.Fatalf("%v", lines)
	}
}
