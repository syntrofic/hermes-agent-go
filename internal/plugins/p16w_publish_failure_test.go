package plugins

import (
	"testing"
)

func TestPublishFailureClassAndInstallFailLine(t *testing.T) {
	if PublishFailureClass("consent_declined", false, false, false) != "consent_declined" {
		t.Fatal("tagged")
	}
	if PublishFailureClass("other", true, false, false) != "permission" {
		t.Fatal("permission")
	}
	if PublishFailureClass("", false, true, false) != "filesystem_error" {
		t.Fatal("fs")
	}
	if PublishFailureClass("", false, true, true) != "deps_failed" {
		t.Fatal("conn os")
	}
	if PublishFailureClass("", false, false, false) != "deps_failed" {
		t.Fatal("default")
	}
	if InstallCmdFailLine(true, "TESTONLY-scan") != "Blocked: TESTONLY-scan" {
		t.Fatal("blocked")
	}
	if InstallCmdFailLine(false, "TESTONLY-err") != "Error: TESTONLY-err" {
		t.Fatal("error")
	}
}

func TestRecordedInstallSourceAndPlan(t *testing.T) {
	if RecordedInstallSource("TESTONLY-cat", "anything") != "catalog" {
		t.Fatal("catalog")
	}
	if RecordedInstallSource("", "file:///tmp/TESTONLY/plugin") != "local" {
		t.Fatal("local")
	}
	if RecordedInstallSource("", "https://example.invalid/TESTONLY.git") != "url" {
		t.Fatal("url")
	}
	ok := PlanRecordedInstallAdmit("TESTONLY-cat", "x", false, false, "")
	if ok.Outcome != RecordedInstallWouldRun || ok.Source != "catalog" || ok.FailLine != "" {
		t.Fatalf("%+v", ok)
	}
	fail := PlanRecordedInstallAdmit("", "https://example.invalid/TESTONLY.git", true, true, "TESTONLY-blocked")
	if fail.Outcome != RecordedInstallWouldFail || fail.Source != "url" ||
		fail.FailLine != "Blocked: TESTONLY-blocked" {
		t.Fatalf("%+v", fail)
	}
}
