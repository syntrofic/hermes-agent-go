package plugins

import (
	"fmt"
	"regexp"
	"strings"
)

// ExactCommitSHARe is official _EXACT_COMMIT_RE (full 40-hex SHA).
var ExactCommitSHARe = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)

// RefMustBeFullCommitSHAError is _normalize_exact_revision's refuse.
func RefMustBeFullCommitSHAError() string {
	return "--ref must be a full 40-character commit SHA."
}

// NormalizeExactRevision is official _normalize_exact_revision over a fixture
// string (no git). Returns lowercased SHA, or ("", RefMustBeFullCommitSHAError()).
func NormalizeExactRevision(ref string) (string, string) {
	if !ExactCommitSHARe.MatchString(ref) {
		return "", RefMustBeFullCommitSHAError()
	}
	return strings.ToLower(ref), ""
}

// GitCommitCouldNotBeFetchedPrefix is _checkout_exact_revision's fetch refuse prefix.
// revision must be a TESTONLY 40-hex fixture — never a live remote SHA list.
func GitCommitCouldNotBeFetchedPrefix(revision string) string {
	return fmt.Sprintf("Git commit '%s' could not be fetched:\n", revision)
}

// GitCheckoutOfCommitFailedPrefix is _checkout_exact_revision's checkout refuse prefix.
func GitCheckoutOfCommitFailedPrefix(revision string) string {
	return fmt.Sprintf("Git checkout of commit '%s' failed:\n", revision)
}

// GitCommitVerbTimedOutError is _checkout_exact_revision's TimeoutExpired refuse.
// verb is "fetch" or "checkout"; revision/timeout are fixtures.
func GitCommitVerbTimedOutError(verb, revision string, timeout int) string {
	return fmt.Sprintf(
		"Git %s of commit '%s' timed out after %d seconds. %s",
		verb, revision, timeout, CloneTimeoutHint)
}

// CheckedOutRevisionMismatchError is _checkout_exact_revision's HEAD≠requested refuse.
// actual/requested are TESTONLY hex fixtures — never live repo paths.
func CheckedOutRevisionMismatchError(actual, requested string) string {
	return fmt.Sprintf(
		"Checked-out revision '%s' does not match requested commit '%s'.",
		actual, requested)
}

// CouldNotEnableSparseCheckoutPrefix is _restrict_checkout_to_subdir's config refuse.
func CouldNotEnableSparseCheckoutPrefix() string {
	return "Could not enable sparse checkout:\n"
}

// GitCloneTimedOutError is _clone_plugin_repo's clone TimeoutExpired refuse.
func GitCloneTimedOutError(cloneTimeout int) string {
	return fmt.Sprintf(
		"Git clone timed out after %d seconds. %s",
		cloneTimeout, CloneTimeoutHint)
}

// GitSubdirCheckoutTimedOutError is the subdirectory checkout TimeoutExpired refuse.
func GitSubdirCheckoutTimedOutError(cloneTimeout int) string {
	return fmt.Sprintf(
		"Git checkout timed out after %d seconds. %s",
		cloneTimeout, CloneTimeoutHint)
}

// CouldNotReadPluginInstallMetadataError is _read_install_metadata's OS/JSON refuse.
// excText must be a TESTONLY fixture — never echo real paths or secrets.
func CouldNotReadPluginInstallMetadataError(excText string) string {
	return fmt.Sprintf("Could not read plugin install metadata: %s", excText)
}

// PluginInstallMetadataMustBeJSONObjectError is the non-object metadata refuse.
func PluginInstallMetadataMustBeJSONObjectError() string {
	return "Plugin install metadata must be a JSON object."
}

// CheckoutExactVerify outcomes for PlanCheckoutExactVerify.
const (
	CheckoutExactMatch    = "match"
	CheckoutExactMismatch = "mismatch"
)

// CheckoutExactVerifyPlan is the fixture HEAD-vs-resolved check (no git).
type CheckoutExactVerifyPlan struct {
	Outcome string
	Message string // mismatch typography when Outcome == CheckoutExactMismatch
}

// PlanCheckoutExactVerify mirrors _checkout_exact_revision's final HEAD guard
// over fixtures. resolved empty → compare against requested (official peel miss).
func PlanCheckoutExactVerify(actualHEAD, requested, resolved string) CheckoutExactVerifyPlan {
	want := resolved
	if want == "" {
		want = requested
	}
	if strings.ToLower(actualHEAD) == strings.ToLower(want) {
		return CheckoutExactVerifyPlan{Outcome: CheckoutExactMatch}
	}
	return CheckoutExactVerifyPlan{
		Outcome: CheckoutExactMismatch,
		Message: CheckedOutRevisionMismatchError(actualHEAD, requested),
	}
}
