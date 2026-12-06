package plugins

import "strings"

// PublishFailureClass is official _publish_failure_class over fixtures (no exception objects).
// tagged is the PluginOperationError tagged_failure_class fixture ("" or "other" → fall through).
// isPermission / isOSError / isConnOrTimeout mirror isinstance checks on the raised exc.
func PublishFailureClass(tagged string, isPermission, isOSError, isConnOrTimeout bool) string {
	if tagged != "" && tagged != "other" {
		return tagged
	}
	if isPermission {
		return "permission"
	}
	if isOSError && !isConnOrTimeout {
		return "filesystem_error"
	}
	return "deps_failed"
}

// InstallCmdFailLine is cmd_install's PluginOperationError / PluginScanBlocked console refuse
// (plain; Rich markup stripped). blocked=true → "Blocked:"; else "Error:".
// detail must be a TESTONLY fixture — never pass scan body or secrets.
func InstallCmdFailLine(blocked bool, detail string) string {
	if blocked {
		return UpdateBlockedLine(detail)
	}
	return UpdateErrorLine(detail)
}

// RecordedInstallSource is recorded_install's shared-metrics source label (no metrics write).
// catalogName non-empty → "catalog"; identifier with file:// prefix → "local"; else "url".
func RecordedInstallSource(catalogName, identifier string) string {
	if strings.TrimSpace(catalogName) != "" {
		return "catalog"
	}
	if strings.HasPrefix(identifier, "file://") {
		return "local"
	}
	return "url"
}

// RecordedInstall outcomes for PlanRecordedInstallAdmit.
const (
	RecordedInstallWouldRun  = "would_run"
	RecordedInstallWouldFail = "would_fail"
)

// RecordedInstallPlan is the fixture admit for recorded_install (no install / no metrics).
type RecordedInstallPlan struct {
	Outcome  string
	Source   string
	FailLine string // set when WouldFail
}

// PlanRecordedInstallAdmit shapes the source label and optional fail console line.
// wouldFail/blocked/detail are fixtures; does not run install or record metrics.
func PlanRecordedInstallAdmit(catalogName, identifier string, wouldFail, blocked bool, detail string) RecordedInstallPlan {
	src := RecordedInstallSource(catalogName, identifier)
	if wouldFail {
		return RecordedInstallPlan{
			Outcome:  RecordedInstallWouldFail,
			Source:   src,
			FailLine: InstallCmdFailLine(blocked, detail),
		}
	}
	return RecordedInstallPlan{Outcome: RecordedInstallWouldRun, Source: src}
}
