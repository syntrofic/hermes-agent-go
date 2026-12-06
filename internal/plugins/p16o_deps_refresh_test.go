package plugins

import (
	"strings"
	"testing"
)

func TestDepsRefreshRefuseTypography(t *testing.T) {
	node := NodeDependenciesCouldNotBeRefreshedError("TESTONLY-npm-reason")
	if !strings.Contains(node, "Node dependencies could not be refreshed: TESTONLY-npm-reason") ||
		!strings.Contains(node, "unchanged") {
		t.Fatalf("%q", node)
	}
	unatt := UpdateDeclaresNewPythonDepsRefuse("TESTONLY-p", []string{"TESTONLY-pkg>=1"})
	if !strings.Contains(unatt, "new Python dependencies (TESTONLY-pkg>=1)") ||
		!strings.Contains(unatt, "`hermes plugins update TESTONLY-p`") {
		t.Fatalf("%q", unatt)
	}
	empty := UpdateDeclaresNewPythonDepsRefuse("TESTONLY-p", nil)
	if !strings.Contains(empty, "in its pyproject.toml") {
		t.Fatalf("%q", empty)
	}
	dec := UpdateDeclinedError("dependency install declined")
	if !strings.HasPrefix(dec, "Update declined: dependency install declined.") ||
		!strings.Contains(dec, "unchanged") {
		t.Fatalf("%q", dec)
	}
}

func TestPlanRefreshDeclaredDependencies(t *testing.T) {
	nodeFail := PlanRefreshDeclaredDependencies(
		true, "TESTONLY-npm", true, true, true, []string{"TESTONLY-a"}, true, true, "TESTONLY-p")
	if nodeFail.Outcome != RefreshDepsNodeFailed || nodeFail.Message == "" {
		t.Fatalf("%+v", nodeFail)
	}
	disabled := PlanRefreshDeclaredDependencies(
		false, "", false, true, false, []string{"TESTONLY-a"}, false, false, "TESTONLY-p")
	if disabled.Outcome != RefreshDepsDisabledSkip {
		t.Fatalf("%+v", disabled)
	}
	noNeed := PlanRefreshDeclaredDependencies(
		false, "", true, false, false, nil, false, false, "TESTONLY-p")
	if noNeed.Outcome != RefreshDepsNoNeed {
		t.Fatalf("%+v", noNeed)
	}
	stillNeed := PlanRefreshDeclaredDependencies(
		false, "", true, true, true, nil, false, false, "TESTONLY-p")
	if stillNeed.Outcome != RefreshDepsNoNeed {
		t.Fatalf("added empty + before_needs: %+v", stillNeed)
	}
	unatt := PlanRefreshDeclaredDependencies(
		false, "", true, true, false, []string{"TESTONLY-a"}, false, false, "TESTONLY-p")
	if unatt.Outcome != RefreshDepsUnattended ||
		unatt.Message != UpdateDeclaresNewPythonDepsRefuse("TESTONLY-p", []string{"TESTONLY-a"}) {
		t.Fatalf("%+v", unatt)
	}
	decline := PlanRefreshDeclaredDependencies(
		false, "", true, true, false, []string{"TESTONLY-a"}, true, false, "TESTONLY-p")
	if decline.Outcome != RefreshDepsDeclined ||
		!strings.Contains(decline.Message, ConsentRefusalDeclined().Text) {
		t.Fatalf("%+v", decline)
	}
	ok := PlanRefreshDeclaredDependencies(
		false, "", true, true, false, []string{"TESTONLY-a"}, true, true, "TESTONLY-p")
	if ok.Outcome != RefreshDepsWouldConsent || ok.Message != "" {
		t.Fatalf("%+v", ok)
	}
}

func TestAutostashAndPublishConsentTypography(t *testing.T) {
	plain := AutostashCouldNotStashError("")
	if !strings.Contains(plain, "could not be stashed") || strings.Contains(plain, "\n") {
		t.Fatalf("%q", plain)
	}
	with := AutostashCouldNotStashError("TESTONLY-scrubbed")
	if !strings.HasSuffix(with, "\nTESTONLY-scrubbed") {
		t.Fatalf("%q", with)
	}
	rev := CouldNotDetermineInstalledGitRevisionError("TESTONLY-rev-err")
	if !strings.HasPrefix(rev, CouldNotDetermineInstalledGitRevisionPrefix()) ||
		!strings.Contains(rev, "TESTONLY-rev-err") {
		t.Fatalf("%q", rev)
	}

	if InstallDeclinedError("TESTONLY-reason") != "Install declined: TESTONLY-reason. Nothing was installed." {
		t.Fatal("install declined")
	}
	if !strings.Contains(ReinstallDeclinedError("TESTONLY-reason"), "Reinstall declined:") ||
		!strings.Contains(ReinstallDeclinedError("TESTONLY-reason"), "unchanged") {
		t.Fatal("reinstall declined")
	}
	if PlanPublishConsentRefuse(false, false, true, true, "x") != "" {
		t.Fatal("no require")
	}
	if PlanPublishConsentRefuse(true, true, true, true, "x") != "" {
		t.Fatal("assume consent")
	}
	if PlanPublishConsentRefuse(true, false, false, true, "x") != "" {
		t.Fatal("not enabled")
	}
	if PlanPublishConsentRefuse(true, false, true, true, "TESTONLY-r") != ReinstallDeclinedError("TESTONLY-r") {
		t.Fatal("reinstall path")
	}
	if PlanPublishConsentRefuse(true, false, true, false, "TESTONLY-r") != InstallDeclinedError("TESTONLY-r") {
		t.Fatal("install path")
	}
}
