package plugins

import (
	"strings"
	"testing"
)

func TestSubdirCheckoutAndMetadataLockTypography(t *testing.T) {
	pref := GitSubdirCheckoutFailedPrefix()
	if pref != "Git checkout of the plugin subdirectory failed:\n" {
		t.Fatalf("%q", pref)
	}
	if InstallMetadataLockTimeoutSeconds != 10.0 {
		t.Fatalf("%v", InstallMetadataLockTimeoutSeconds)
	}
	if InstallMetadataLockTimeoutError() != "Timed out waiting for the plugin install metadata lock" {
		t.Fatal("lock timeout")
	}
	if InstallMetadataLockFileName() != ".install-metadata.json.lock" {
		t.Fatal("lock name")
	}
	to := GitSubdirCheckoutTimedOutError(int(InstallMetadataLockTimeoutSeconds))
	if !strings.Contains(to, "Git checkout timed out after 10 seconds.") {
		t.Fatalf("%q", to)
	}
}

func TestSparseCheckoutPatternAndPlan(t *testing.T) {
	plain := SparseCheckoutPattern("TESTONLY-plugins/foo")
	if plain != "/TESTONLY-plugins/foo/\n" {
		t.Fatalf("%q", plain)
	}
	if SparseCheckoutPattern("/TESTONLY-x/") != "/TESTONLY-x/\n" {
		t.Fatal("trim")
	}
	esc := SparseCheckoutPattern(`TESTONLY-a\b*c?d[e]`)
	if esc != "/TESTONLY-a\\\\b\\*c\\?d\\[e]/\n" {
		t.Fatalf("%q", esc)
	}
	plan := PlanRestrictCheckoutToSubdir("TESTONLY-sub")
	if plan.EnablePrefix != CouldNotEnableSparseCheckoutPrefix() ||
		plan.Pattern != "/TESTONLY-sub/\n" {
		t.Fatalf("%+v", plan)
	}
}

func TestPlanClonePluginSubdirEarly(t *testing.T) {
	miss := PlanClonePluginSubdirEarly(false)
	if miss.Outcome != CloneSubdirGitMissing || miss.Message != GitNotInstalledOrNotInPATH() {
		t.Fatalf("%+v", miss)
	}
	ok := PlanClonePluginSubdirEarly(true)
	if ok.Outcome != CloneSubdirWouldClone || ok.Message != "" {
		t.Fatalf("%+v", ok)
	}
	if !strings.HasPrefix(GitSubdirCheckoutFailedPrefix(), "Git checkout of the plugin subdirectory failed:") {
		t.Fatal("subdir prefix")
	}
}
