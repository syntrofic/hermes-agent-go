package plugins

import (
	"fmt"
	"regexp"
	"strings"
)

// GitSubdirCheckoutFailedPrefix is _clone_plugin_repo's subdirectory checkout refuse prefix.
func GitSubdirCheckoutFailedPrefix() string {
	return "Git checkout of the plugin subdirectory failed:\n"
}

// InstallMetadataLockTimeoutSeconds is official _install_metadata_lock's flock timeout.
const InstallMetadataLockTimeoutSeconds = 10.0

// InstallMetadataLockTimeoutError is the TimeoutError message when the sidecar lock is busy.
// No lock acquire / no mkdir / no write.
func InstallMetadataLockTimeoutError() string {
	return "Timed out waiting for the plugin install metadata lock"
}

// InstallMetadataLockFileName is the sidecar lock basename
// (“.install-metadata.json“ → “.install-metadata.json.lock“).
func InstallMetadataLockFileName() string {
	return ".install-metadata.json.lock"
}

// sparseCheckoutEscapeRe matches official re.sub(r"([\\*?\[])", ...) metacharacters.
var sparseCheckoutEscapeRe = regexp.MustCompile(`[\\*?[]`)

// SparseCheckoutPattern is the classic info/sparse-checkout file body for *subdir*
// (official _restrict_checkout_to_subdir). Fixture-only: no mkdir, no write, no git.
// subdir should be a TESTONLY relative segment — never echo real absolute paths.
func SparseCheckoutPattern(subdir string) string {
	trimmed := strings.Trim(subdir, "/")
	escaped := sparseCheckoutEscapeRe.ReplaceAllStringFunc(trimmed, func(m string) string {
		return `\` + m
	})
	return fmt.Sprintf("/%s/\n", escaped)
}

// RestrictCheckoutToSubdirPlan is the fixture plan for _restrict_checkout_to_subdir (no write).
type RestrictCheckoutToSubdirPlan struct {
	EnablePrefix string // CouldNotEnableSparseCheckoutPrefix
	Pattern      string // SparseCheckoutPattern body that would be written
}

// PlanRestrictCheckoutToSubdir mirrors _restrict_checkout_to_subdir over fixtures.
// Does not enable sparse-checkout, mkdir .git/info, or write the pattern file.
func PlanRestrictCheckoutToSubdir(subdir string) RestrictCheckoutToSubdirPlan {
	return RestrictCheckoutToSubdirPlan{
		EnablePrefix: CouldNotEnableSparseCheckoutPrefix(),
		Pattern:      SparseCheckoutPattern(subdir),
	}
}

// ClonePluginSubdir outcomes for PlanClonePluginSubdirEarly.
const (
	CloneSubdirGitMissing = "git_missing"
	CloneSubdirWouldClone = "would_clone"
)

// ClonePluginSubdirPlan is the early-admit fixture for _clone_plugin_repo with subdir
// (no clone / fetch / sparse write / checkout).
type ClonePluginSubdirPlan struct {
	Outcome string
	Message string // set when Outcome == CloneSubdirGitMissing
}

// PlanClonePluginSubdirEarly admits the git-missing refuse before any network/fs mutate.
// gitAvailable is a fixture flag (no PATH probe).
func PlanClonePluginSubdirEarly(gitAvailable bool) ClonePluginSubdirPlan {
	if !gitAvailable {
		return ClonePluginSubdirPlan{
			Outcome: CloneSubdirGitMissing,
			Message: GitNotInstalledOrNotInPATH(),
		}
	}
	return ClonePluginSubdirPlan{Outcome: CloneSubdirWouldClone}
}
