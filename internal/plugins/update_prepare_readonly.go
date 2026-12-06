package plugins

import (
	"fmt"
	"strings"
)

// UpdatePreparePinnedRefuse is update_plugin's pinned (non-catalog) refuse.
func UpdatePreparePinnedRefuse(pluginDirName string) string {
	return fmt.Sprintf(
		"Plugin '%s' is pinned; reinstall with an explicit --ref to change it.",
		pluginDirName)
}

// UpdatePrepareNoOwnedGitRefuse is update_plugin when source/checkout is missing.
func UpdatePrepareNoOwnedGitRefuse(pluginDirName string) string {
	return fmt.Sprintf(
		"Plugin '%s' has no owned Git checkout; reinstall from its source.",
		pluginDirName)
}

// UpdateFeedMustSelectCommitOrSource is update_plugin's feed artifact refuse.
func UpdateFeedMustSelectCommitOrSource() string {
	return "Update feed must select a commit or the recorded Git source."
}

// UpdatePreparePinnedFeedLocalChangesRefuse is feed-pin path with dirty tree.
func UpdatePreparePinnedFeedLocalChangesRefuse() string {
	return "Pinned feed update has local changes; save them before updating."
}

// UpdatePrepareNameChangedRefuse is when manifest name ≠ installed dir name (git path).
func UpdatePrepareNameChangedRefuse() string {
	return "The updated plugin changed its installed name; reinstall it explicitly."
}

// UpdatePrepareRenameCollisionRefuse is when renamed target already exists.
func UpdatePrepareRenameCollisionRefuse(installedName string) string {
	return fmt.Sprintf(
		"The updated plugin renamed itself to '%s', but that plugin already exists.",
		installedName)
}

// UpdatePrepareConcurrentChangeRefuse is when live tree digests diverge during prepare.
func UpdatePrepareConcurrentChangeRefuse() string {
	return "Plugin files changed while preparing the update; retry."
}

// CouldNotInspectPluginEditsError is _git_or_raise failure_prefix + detail.
// detail must be a TESTONLY fixture — never echo real git stderr.
func CouldNotInspectPluginEditsError(detail string) string {
	return "Could not inspect plugin edits: " + detail
}

// UpdatedToCatalogPinOutput is catalog re-pin success output (no clone).
// revision may be truncated by caller; full TESTONLY sha fixtures are fine.
func UpdatedToCatalogPinOutput(revision string) string {
	return "Updated to catalog pin " + revision
}

// UpdatedToFeedCommitOutput is feed-pin checkout success output (no checkout).
func UpdatedToFeedCommitOutput(feedRevision string) string {
	return "Updated to feed commit " + feedRevision
}

// GitNotInstalledOrNotInPATH is _git_pull_plugin_dir's missing-git refuse.
func GitNotInstalledOrNotInPATH() string {
	return "git is not installed or not in PATH."
}

// GitPullFailedDefault is the fallback when _safe_git_error is empty.
func GitPullFailedDefault() string {
	return "git pull failed."
}

// GitOperationTimedOut is _git_pull_plugin_dir's timeout refuse.
func GitOperationTimedOut() string {
	return "Git operation timed out after 60 seconds."
}

// LocalChangesRestoredNote is autostash re-apply success on pull failure.
func LocalChangesRestoredNote() string {
	return "Local changes were restored."
}

// LocalChangesPreservedInStashNote is autostash re-apply failure on pull failure.
func LocalChangesPreservedInStashNote() string {
	return "Local changes are preserved in git stash (restore with: git stash pop)."
}

// LocalChangesReAppliedNote is autostash re-apply success after a successful pull.
func LocalChangesReAppliedNote() string {
	return "Local changes were re-applied on top of the update."
}

// LocalChangesConflictedWithUpdateNote is conflicted re-apply after successful pull.
// targetDisplay must be a TESTONLY path fixture — never echo real plugin paths.
func LocalChangesConflictedWithUpdateNote(targetDisplay string) string {
	return "⚠ Local changes in this plugin conflicted with the update and " +
		"were NOT re-applied. They are preserved in git stash — inspect " +
		"with `git stash show -p` and re-apply with " +
		"`git stash pop` inside " + targetDisplay + "."
}

// GitPullPluginOutcome kinds for PlanGitPullPluginOutcome.
const (
	GitPullOK                  = "ok"
	GitPullOKReapplied         = "ok_reapplied"
	GitPullOKConflictStashed   = "ok_conflict_stashed"
	GitPullFail                = "fail"
	GitPullFailRestored        = "fail_restored"
	GitPullFailStashed         = "fail_stashed"
	GitPullNoGit               = "no_git"
	GitPullForeign             = "foreign"
	GitPullTimeout             = "timeout"
)

// GitPullPluginPlan is the fixture plan for _git_pull_plugin_dir (no pull / no stash).
type GitPullPluginPlan struct {
	OK      bool
	Outcome string
	Output  string
}

// PlanGitPullPluginOutcome mirrors _git_pull_plugin_dir branches over fixtures.
// Does not invoke git, pull, stash, or write. foreignError / pullError / pulledStdout
// and targetDisplay must be TESTONLY fixtures — never real paths or git stderr with secrets.
func PlanGitPullPluginOutcome(
	gitAvailable bool,
	foreignError string,
	autostashError string,
	hadStash bool,
	pullOK bool,
	pullError string,
	pulledStdout string,
	reapplyOK bool,
	targetDisplay string,
	timedOut bool,
) GitPullPluginPlan {
	if !gitAvailable {
		return GitPullPluginPlan{OK: false, Outcome: GitPullNoGit, Output: GitNotInstalledOrNotInPATH()}
	}
	if timedOut {
		return GitPullPluginPlan{OK: false, Outcome: GitPullTimeout, Output: GitOperationTimedOut()}
	}
	if foreignError != "" {
		return GitPullPluginPlan{OK: false, Outcome: GitPullForeign, Output: foreignError}
	}
	if autostashError != "" {
		return GitPullPluginPlan{OK: false, Outcome: GitPullFail, Output: autostashError}
	}
	if !pullOK {
		err := pullError
		if err == "" {
			err = GitPullFailedDefault()
		}
		if !hadStash {
			return GitPullPluginPlan{OK: false, Outcome: GitPullFail, Output: err}
		}
		note := LocalChangesPreservedInStashNote()
		outcome := GitPullFailStashed
		if reapplyOK {
			note = LocalChangesRestoredNote()
			outcome = GitPullFailRestored
		}
		return GitPullPluginPlan{OK: false, Outcome: outcome, Output: err + "\n" + note}
	}
	pulled := strings.TrimSpace(pulledStdout)
	if !hadStash {
		return GitPullPluginPlan{OK: true, Outcome: GitPullOK, Output: pulled}
	}
	if reapplyOK {
		return GitPullPluginPlan{
			OK: true, Outcome: GitPullOKReapplied,
			Output: pulled + "\n" + LocalChangesReAppliedNote(),
		}
	}
	return GitPullPluginPlan{
		OK: true, Outcome: GitPullOKConflictStashed,
		Output: pulled + "\n" + LocalChangesConflictedWithUpdateNote(targetDisplay),
	}
}

// PlanUpdatePrepareEarlyRefuse mirrors update_plugin's early refuses over fixtures.
// Does not clone, pull, scan, or publish. Returns refuse text or "" when admitted to later stages.
func PlanUpdatePrepareEarlyRefuse(
	pluginDirName string,
	catalogEntry bool,
	pinned bool,
	source string,
	hasGitDir bool,
	needsTrusting string,
) string {
	if !catalogEntry && pinned {
		return UpdatePreparePinnedRefuse(pluginDirName)
	}
	if source == "" || (!catalogEntry && !hasGitDir) {
		return UpdatePrepareNoOwnedGitRefuse(pluginDirName)
	}
	if !catalogEntry && needsTrusting != "" {
		return needsTrusting
	}
	return ""
}
