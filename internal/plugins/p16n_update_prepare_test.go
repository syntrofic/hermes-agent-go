package plugins

import (
	"strings"
	"testing"
)

func TestUpdatePrepareRefuseTypography(t *testing.T) {
	if UpdatePreparePinnedRefuse("TESTONLY-p") !=
		"Plugin 'TESTONLY-p' is pinned; reinstall with an explicit --ref to change it." {
		t.Fatal("pinned")
	}
	if UpdatePrepareNoOwnedGitRefuse("TESTONLY-p") !=
		"Plugin 'TESTONLY-p' has no owned Git checkout; reinstall from its source." {
		t.Fatal("no git")
	}
	if UpdateFeedMustSelectCommitOrSource() != "Update feed must select a commit or the recorded Git source." {
		t.Fatal("feed")
	}
	if UpdatePreparePinnedFeedLocalChangesRefuse() !=
		"Pinned feed update has local changes; save them before updating." {
		t.Fatal("local")
	}
	if UpdatePrepareNameChangedRefuse() !=
		"The updated plugin changed its installed name; reinstall it explicitly." {
		t.Fatal("rename")
	}
	if !strings.Contains(UpdatePrepareRenameCollisionRefuse("TESTONLY-new"), "already exists") {
		t.Fatal("collision")
	}
	if UpdatePrepareConcurrentChangeRefuse() !=
		"Plugin files changed while preparing the update; retry." {
		t.Fatal("concurrent")
	}
	if CouldNotInspectPluginEditsError("TESTONLY-detail") !=
		"Could not inspect plugin edits: TESTONLY-detail" {
		t.Fatal("inspect")
	}
	if UpdatedToCatalogPinOutput("deadbeef") != "Updated to catalog pin deadbeef" {
		t.Fatal("catalog pin")
	}
	if UpdatedToFeedCommitOutput("cafebabe") != "Updated to feed commit cafebabe" {
		t.Fatal("feed commit")
	}
}

func TestPlanUpdatePrepareEarlyRefuse(t *testing.T) {
	if PlanUpdatePrepareEarlyRefuse("TESTONLY-p", false, true, "https://example.invalid/TESTONLY.git", true, "") !=
		UpdatePreparePinnedRefuse("TESTONLY-p") {
		t.Fatal("pinned")
	}
	if PlanUpdatePrepareEarlyRefuse("TESTONLY-p", false, false, "", false, "") !=
		UpdatePrepareNoOwnedGitRefuse("TESTONLY-p") {
		t.Fatal("empty source")
	}
	if PlanUpdatePrepareEarlyRefuse("TESTONLY-p", false, false, "src", false, "") !=
		UpdatePrepareNoOwnedGitRefuse("TESTONLY-p") {
		t.Fatal("no .git")
	}
	trust := "TESTONLY-needs-trusting"
	if PlanUpdatePrepareEarlyRefuse("TESTONLY-p", false, false, "src", true, trust) != trust {
		t.Fatal("trust")
	}
	if PlanUpdatePrepareEarlyRefuse("TESTONLY-p", true, true, "src", false, "") != "" {
		t.Fatal("catalog admits past pin gate")
	}
	if PlanUpdatePrepareEarlyRefuse("TESTONLY-p", false, false, "src", true, "") != "" {
		t.Fatal("ok")
	}
}

func TestPlanGitPullPluginOutcome(t *testing.T) {
	if GitNotInstalledOrNotInPATH() != "git is not installed or not in PATH." {
		t.Fatal("no git text")
	}
	noGit := PlanGitPullPluginOutcome(false, "", "", false, false, "", "", false, "", false)
	if noGit.OK || noGit.Outcome != GitPullNoGit || noGit.Output != GitNotInstalledOrNotInPATH() {
		t.Fatalf("%+v", noGit)
	}
	timeout := PlanGitPullPluginOutcome(true, "", "", false, false, "", "", false, "", true)
	if timeout.OK || timeout.Outcome != GitPullTimeout || timeout.Output != GitOperationTimedOut() {
		t.Fatalf("%+v", timeout)
	}
	foreign := PlanGitPullPluginOutcome(true, ForeignCheckoutError("/TESTONLY/p", "/TESTONLY/home"), "", false, false, "", "", false, "", false)
	if foreign.OK || foreign.Outcome != GitPullForeign || !strings.Contains(foreign.Output, "not its own git checkout") {
		t.Fatalf("%+v", foreign)
	}
	stashFail := PlanGitPullPluginOutcome(true, "", "TESTONLY-stash-err", false, false, "", "", false, "", false)
	if stashFail.OK || stashFail.Output != "TESTONLY-stash-err" {
		t.Fatalf("%+v", stashFail)
	}

	failPlain := PlanGitPullPluginOutcome(true, "", "", false, false, "", "", false, "", false)
	if failPlain.OK || failPlain.Outcome != GitPullFail || failPlain.Output != GitPullFailedDefault() {
		t.Fatalf("%+v", failPlain)
	}
	failRestored := PlanGitPullPluginOutcome(true, "", "", true, false, "TESTONLY-pull-err", "", true, "", false)
	if failRestored.OK || failRestored.Outcome != GitPullFailRestored ||
		!strings.Contains(failRestored.Output, "TESTONLY-pull-err") ||
		!strings.Contains(failRestored.Output, LocalChangesRestoredNote()) {
		t.Fatalf("%+v", failRestored)
	}
	failStashed := PlanGitPullPluginOutcome(true, "", "", true, false, "TESTONLY-pull-err", "", false, "", false)
	if failStashed.Outcome != GitPullFailStashed || !strings.Contains(failStashed.Output, LocalChangesPreservedInStashNote()) {
		t.Fatalf("%+v", failStashed)
	}

	ok := PlanGitPullPluginOutcome(true, "", "", false, true, "", "Already up to date.", false, "", false)
	if !ok.OK || ok.Outcome != GitPullOK || ok.Output != "Already up to date." {
		t.Fatalf("%+v", ok)
	}
	reapplied := PlanGitPullPluginOutcome(true, "", "", true, true, "", "Updating...", true, "", false)
	if !reapplied.OK || reapplied.Outcome != GitPullOKReapplied ||
		!strings.Contains(reapplied.Output, LocalChangesReAppliedNote()) {
		t.Fatalf("%+v", reapplied)
	}
	conflict := PlanGitPullPluginOutcome(true, "", "", true, true, "", "Updating...", false, "/TESTONLY/plugins/TESTONLY-p", false)
	if !conflict.OK || conflict.Outcome != GitPullOKConflictStashed ||
		!strings.Contains(conflict.Output, "conflicted with the update") ||
		!strings.Contains(conflict.Output, "/TESTONLY/plugins/TESTONLY-p") {
		t.Fatalf("%+v", conflict)
	}
}
