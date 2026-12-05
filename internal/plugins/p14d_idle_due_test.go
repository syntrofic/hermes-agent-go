package plugins

import (
	"strings"
	"testing"
	"time"
)

func TestIdleDueReadonlyImmediateAndPaused(t *testing.T) {
	now := time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC)
	r := IdleDueReadonly(true, nil, "immediate", 1, now)
	if r.Due || r.WouldSeed {
		t.Fatalf("%+v", r)
	}
	r = IdleDueReadonly(false, nil, "immediate", 1, now)
	if !r.Due || r.WouldSeed {
		t.Fatalf("%+v", r)
	}
	// defer + nil last → would seed, not due (no write)
	r = IdleDueReadonly(false, nil, "defer", 1, now)
	if r.Due || !r.WouldSeed || r.SeedSummary != "deferred first run: runs after one interval" {
		t.Fatalf("%+v", r)
	}
}

func TestIntervalDueReadonlyCompare(t *testing.T) {
	now := time.Date(2020, 1, 1, 2, 0, 0, 0, time.UTC)
	r := IntervalDueReadonly("2020-01-01T00:00:00+00:00", 1, now)
	if !r.Due || r.WouldSeed {
		t.Fatalf("expected due %+v", r)
	}
	r = IntervalDueReadonly("2020-01-01T00:00:00+00:00", 3, now)
	if r.Due {
		t.Fatalf("not yet %+v", r)
	}
	// naive last treated as UTC
	r = IntervalDueReadonly("2020-01-01T00:00:00", 2, now)
	if !r.Due {
		t.Fatalf("naive %+v", r)
	}
	r = IntervalDueReadonly("not-a-time", 1, now)
	if r.Due || !r.WouldSeed {
		t.Fatalf("%+v", r)
	}
}

func TestIdleRunGateAndDetailLine(t *testing.T) {
	now := time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC)
	// min idle not met
	r := IdleRunGateReadonly(100, 1, false, nil, "immediate", 1, now)
	if r.Due {
		t.Fatal("min idle")
	}
	if !IdleMinIdleMet(3600, 1) || IdleMinIdleMet(3599, 1) {
		t.Fatal("min idle met")
	}
	r = IdleRunGateReadonly(3600, 1, false, nil, "immediate", 1, now)
	if !r.Due {
		t.Fatalf("%+v", r)
	}

	st := map[string]any{"last_error": "TESTONLY boom", "last_summary": "sum"}
	if FormatIdleTaskDetailLine(st) != "    TESTONLY boom" {
		t.Fatalf("%q", FormatIdleTaskDetailLine(st))
	}
	st = map[string]any{"last_summary": "only summary"}
	if FormatIdleTaskDetailLine(st) != "    only summary" {
		t.Fatalf("%q", FormatIdleTaskDetailLine(st))
	}
	if FormatIdleTaskDetailLine(nil) != "" {
		t.Fatal("empty")
	}
	if !strings.Contains(PluginsSlashIdleTasksHint(), "hermes plugins idle-tasks") {
		t.Fatal("hint")
	}
}
