package plugins

import (
	"strings"
	"testing"
)

func TestCheckPipPluginsInjected(t *testing.T) {
	eps := []PipEntryPoint{
		{Name: "testonly-orphan", DistName: ""},
		{Name: "testonly-missing", DistName: "TESTONLY-missing-dist"},
		{Name: "testonly-unk", DistName: "TESTONLY-unk"},
		{Name: "testonly-up", DistName: "TESTONLY-up"},
		{Name: "testonly-badver", DistName: "TESTONLY-bad"},
	}
	installed := func(dist string) (string, error) {
		switch dist {
		case "TESTONLY-missing-dist":
			return "", ErrPipDistNotFound
		case "TESTONLY-unk":
			return "1.0.0", nil
		case "TESTONLY-up":
			return "1.0.0", nil
		case "TESTONLY-bad":
			return "not-a-ver", nil
		default:
			return "", ErrPipDistNotFound
		}
	}
	pypi := func(dist string) (string, bool) {
		switch dist {
		case "TESTONLY-unk":
			return "", false
		case "TESTONLY-up":
			return "2.0.0", true
		case "TESTONLY-bad":
			return "also-bad", true
		default:
			return "", false
		}
	}
	rs := CheckPipPlugins(eps, installed, pypi)
	if len(rs) != 5 {
		t.Fatalf("%d", len(rs))
	}
	if !strings.Contains(rs[0].Reason, "no owning distribution metadata") {
		t.Fatalf("%q", rs[0].Reason)
	}
	if rs[1].Reason != "distribution 'TESTONLY-missing-dist' not importable" {
		t.Fatalf("%q", rs[1].Reason)
	}
	if rs[2].Reason != "unknown (not on PyPI)" || rs[2].Current != "1.0.0" {
		t.Fatalf("%+v", rs[2])
	}
	if rs[3].UpdateAvailable == nil || !*rs[3].UpdateAvailable || rs[3].Latest != "2.0.0" {
		t.Fatalf("%+v", rs[3])
	}
	if rs[4].UpdateAvailable != nil || !strings.Contains(rs[4].Reason, "cannot compare PyPI version") {
		t.Fatalf("%+v", rs[4])
	}
}

func TestCadenceFingerprintDueCached(t *testing.T) {
	fp := InstallFingerprint(map[string]any{
		"source": "https://github.com/TESTONLY/p.git", "revision": "abc", "pinned": true, "extra": 1,
	})
	if fp["pinned"] != true || fp["revision"] != "abc" || fp["extra"] != nil {
		t.Fatalf("%v", fp)
	}
	if CheckIntervalHours(nil) != 24 || CheckIntervalHours("12") != 12 || CheckIntervalHours(-3) != 0 {
		t.Fatal("interval")
	}
	if CheckIntervalHours(int64(12)) != 12 {
		t.Fatal("int64 interval")
	}
	if CheckIntervalHours("nope") != 24 {
		t.Fatal("bad interval")
	}
	if AutoApplyEnabled(nil) || !AutoApplyEnabled(true) || AutoApplyEnabled(false) {
		t.Fatal("auto apply")
	}
	if !CheckDue(1000, 1, 0, false) { // missing marker
		t.Fatal("due missing")
	}
	if CheckDue(1000, 0, 0, false) { // disabled
		t.Fatal("disabled")
	}
	if CheckDue(1000, 1, 900, true) { // 100s < 3600
		t.Fatal("not due")
	}
	if !CheckDue(1000+3600, 1, 1000, true) {
		t.Fatal("due")
	}

	rows := []map[string]any{{
		"name": "testonly-git", "class": "git", "update_available": true, "latest": "newsha",
		"checked_install": map[string]any{"source": "s", "revision": "old", "pinned": false},
	}}
	meta := map[string]map[string]any{
		"testonly-git": {"source": "s", "revision": "old", "pinned": false},
	}
	got := CachedGitUpdates(rows, meta)
	if got["testonly-git"] != "newsha" {
		t.Fatalf("%v", got)
	}
	meta["testonly-git"]["revision"] = "changed"
	if len(CachedGitUpdates(rows, meta)) != 0 {
		t.Fatal("stale")
	}
	meta["testonly-git"] = map[string]any{"source": "s", "revision": "old", "pinned": true}
	if len(CachedGitUpdates(rows, meta)) != 0 {
		t.Fatal("pinned drop")
	}
}

func TestHeldWithRefAndSummaryLines(t *testing.T) {
	if !HeldWithRef(map[string]any{
		"pinned": true, "catalog": map[string]any{},
	}) {
		t.Fatal("empty catalog pin")
	}
	if !HeldWithRef(map[string]any{
		"pinned": true, "catalog": map[string]any{"pin": ""},
	}) {
		t.Fatal("blank pin")
	}
	if HeldWithRef(map[string]any{
		"pinned": true, "catalog": map[string]any{"pin": "abcdef"},
	}) {
		t.Fatal("explicit pin not held")
	}
	if HeldWithRef(map[string]any{"pinned": false, "catalog": map[string]any{}}) {
		t.Fatal("unpinned")
	}
	got := HeldWithRefReason("testonly-x")
	want := "held with --ref (installed off the catalog pin); `hermes plugins update testonly-x` moves it"
	if got != want {
		t.Fatalf("%q", got)
	}

	lines := UnattendedSummaryLines(UnattendedOutcome{
		Results: []UnattendedResult{
			{Status: "updated", Name: "testonly-a", Detail: "ok"},
			{Status: "needs_review", Name: "testonly-b"},
		},
		Skipped: []UnattendedSkipped{{Name: "testonly-c", Reason: HeldWithRefReason("testonly-c")}},
	})
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "✓ updated  testonly-a  (ok)") {
		t.Fatalf("%s", joined)
	}
	if !strings.Contains(joined, "! needs review  testonly-b") {
		t.Fatalf("%s", joined)
	}
	if !strings.Contains(joined, "skipped testonly-c:") || !strings.Contains(joined, "held with --ref") {
		t.Fatalf("%s", joined)
	}
	if !strings.Contains(joined, "Review those with") || !strings.Contains(joined, "Updated plugins were reloaded") {
		t.Fatalf("%s", joined)
	}
	empty := UnattendedSummaryLines(UnattendedOutcome{})
	if empty[0] != "  No plugin updates to apply." {
		t.Fatalf("%v", empty)
	}
	if PluginsSlashUpdateUsage() == "" || PluginsSlashAutoUpdateUsage() == "" {
		t.Fatal("usage")
	}
	state := PluginsSlashAutoUpdateStateLine(true, 24)
	if state != "Plugin auto-update: on (gateway check every 24h; updates load in new sessions)" {
		t.Fatalf("%q", state)
	}
}
