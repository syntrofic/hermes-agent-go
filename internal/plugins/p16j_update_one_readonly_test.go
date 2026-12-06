package plugins

import (
	"strings"
	"testing"
)

func TestUpdateOneConsoleTypography(t *testing.T) {
	if UpdateProgressLine("TESTONLY-p") != "Updating TESTONLY-p..." {
		t.Fatal("progress")
	}
	if PluginAlreadyUpToDateLine("TESTONLY-p") != "✓ Plugin TESTONLY-p is already up to date." {
		t.Fatal("up to date")
	}
	if PluginUpdatedLine("TESTONLY-p") != "✓ Plugin TESTONLY-p updated." {
		t.Fatal("updated")
	}
	hint := NewCapabilitiesReviewHint("TESTONLY-p")
	if !strings.Contains(hint, "has new capabilities") ||
		!strings.Contains(hint, "`hermes plugins capabilities TESTONLY-p`") {
		t.Fatalf("%q", hint)
	}
}

func TestPlanRecloneAndUpdateOneOutcome(t *testing.T) {
	same := PlanRecloneUpdateOutput(
		"https://example.invalid/TESTONLY.git",
		"aaaaaaaaaaaaaaaa",
		"aaaaaaaaaaaaaaaa",
	)
	if same != RecloneUpdateAlreadyUpToDate() || same != "Already up to date." {
		t.Fatalf("same: %q", same)
	}
	recloneMoved := PlanRecloneUpdateOutput(
		"https://example.invalid/TESTONLY.git",
		"aaaaaaaaaaaaaaaa",
		"bbbbbbbbbbbbbbbb",
	)
	want := ReInstalledFromLine("https://example.invalid/TESTONLY.git", "aaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbb")
	if recloneMoved != want || !strings.Contains(recloneMoved, "aaaaaaaa..bbbbbbbb") {
		t.Fatalf("moved: %q want %q", recloneMoved, want)
	}
	emptyPrev := PlanRecloneUpdateOutput("https://example.invalid/TESTONLY.git", "", "cccccccc")
	if !strings.Contains(emptyPrev, "..cccccccc") && !strings.HasSuffix(emptyPrev, "cccccccc") {
		// previous empty → shortSHA8Prefix("") == ""
		if !strings.Contains(emptyPrev, "Re-installed from") {
			t.Fatalf("empty prev: %q", emptyPrev)
		}
	}

	moved, line := PlanUpdateOneConsoleOutcome("TESTONLY-p", "Already up to date.\n")
	if moved || line != PluginAlreadyUpToDateLine("TESTONLY-p") {
		t.Fatalf("unchanged outcome: %v %q", moved, line)
	}
	movedOK, line2 := PlanUpdateOneConsoleOutcome("TESTONLY-p", "Updating a..b\n")
	if !movedOK || line2 != PluginUpdatedLine("TESTONLY-p") {
		t.Fatalf("moved outcome: %v %q", movedOK, line2)
	}
}

func TestInspectLocalChangesAndPreserveUser(t *testing.T) {
	if InspectLocalChangesGitUnavailable("TESTONLY-p") !=
		"Could not inspect local changes for 'TESTONLY-p': git executable is unavailable." {
		t.Fatal("git unavailable")
	}
	if InspectLocalChangesFailed("TESTONLY-p", "TESTONLY-status-fail") !=
		"Could not inspect local changes for 'TESTONLY-p': TESTONLY-status-fail" {
		t.Fatal("status fail")
	}
	if InspectLocalChangesFailed("TESTONLY-p", "") !=
		"Could not inspect local changes for 'TESTONLY-p': git status failed" {
		t.Fatal("default detail")
	}

	walk := CouldNotPreserveUserFilesError("/TESTONLY/plugins/TESTONLY-p", "TESTONLY-walk")
	if !strings.Contains(walk, "Could not preserve user files from '/TESTONLY/plugins/TESTONLY-p'") {
		t.Fatalf("%q", walk)
	}
	conflict := CannotPreserveUserFileError("TESTONLY-data/cfg.json", "")
	if !strings.Contains(conflict, "Cannot preserve user file 'TESTONLY-data/cfg.json'") ||
		!strings.Contains(conflict, "destination conflicts") ||
		!strings.Contains(conflict, "left unchanged") {
		t.Fatalf("%q", conflict)
	}
	custom := CannotPreserveUserFileError("TESTONLY-a", "TESTONLY-reason")
	if !strings.Contains(custom, "TESTONLY-reason") {
		t.Fatalf("%q", custom)
	}
	sym := CannotPreserveSymlinkedUserFilesError([]string{"TESTONLY-z", "TESTONLY-a"})
	if !strings.Contains(sym, "TESTONLY-a, TESTONLY-z") { // sorted
		t.Fatalf("sorted: %q", sym)
	}
	if !strings.Contains(sym, "links are not followed") {
		t.Fatalf("%q", sym)
	}
}

func TestRepinLocalEditsAndRenameWarnings(t *testing.T) {
	w := LocalEditsNotCarriedWarning(3, "/TESTONLY/backup/TESTONLY-p")
	if !strings.Contains(w, "Local edits to 3 tracked file(s)") ||
		!strings.Contains(w, "/TESTONLY/backup/TESTONLY-p") {
		t.Fatalf("%q", w)
	}
	r := PluginRenamedItselfWarning("TESTONLY-old", "TESTONLY-new")
	if r != "Plugin renamed itself from 'TESTONLY-old' to 'TESTONLY-new'; the old directory was removed." {
		t.Fatalf("%q", r)
	}
	amb := CatalogUpdateAmbiguousRecordError("")
	if !strings.Contains(amb, "ambiguous: missing") {
		t.Fatalf("%q", amb)
	}
	amb2 := CatalogUpdateAmbiguousRecordError("['a', 'b']")
	if !strings.Contains(amb2, "['a', 'b']") {
		t.Fatalf("%q", amb2)
	}
}
