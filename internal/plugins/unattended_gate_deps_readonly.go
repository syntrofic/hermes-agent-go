package plugins

import (
	"fmt"
	"path"
	"strings"
)

// PluginUpdateLockWaitSeconds is official _LOCK_WAIT_SECONDS.
const PluginUpdateLockWaitSeconds = 1.0

// PluginUpdateLockBusyPhrase is the _file_lock busy label passed on timeout.
const PluginUpdateLockBusyPhrase = "plugin update busy"

// PluginUpdateLockRelDir is the cache-relative lock directory under HERMES_HOME.
const PluginUpdateLockRelDir = "cache/plugin-update-locks"

// PluginUpdateLockFileName is the lock basename for a plugin directory name.
func PluginUpdateLockFileName(pluginDirName string) string {
	return pluginDirName + ".lock"
}

// PluginUpdateLockRelPath is hermes_home-relative lock path (fixture naming only).
func PluginUpdateLockRelPath(pluginDirName string) string {
	return path.Join(PluginUpdateLockRelDir, PluginUpdateLockFileName(pluginDirName))
}

// PluginUpdateLockBusyError is plugin_update_lock's TimeoutError → PluginOperationError.
func PluginUpdateLockBusyError(pluginDirName string) string {
	return fmt.Sprintf(
		"Plugin '%s' is already being updated by another Hermes process; "+
			"nothing was changed. Try again when that update finishes.",
		pluginDirName)
}

// PlanPluginUpdateLockAdmit admits taking the update lock over fixtures.
// busy=true → refuse with PluginUpdateLockBusyError; else empty (would enter).
// Does not create lock files, wait, or write.
func PlanPluginUpdateLockAdmit(pluginDirName string, busy bool) string {
	if busy {
		return PluginUpdateLockBusyError(pluginDirName)
	}
	return ""
}

// UnattendedGate outcomes for PlanUnattendedGate.
const (
	UnattendedGateHeld     = "held"
	UnattendedGateReady    = "ready"
	UnattendedGateWidening = "widening"
)

// UnattendedGatePlan is the fixture result of unattended_gate (+ optional surface check).
type UnattendedGatePlan struct {
	Outcome string
	Error   string // HeldWithRef / RepinConsentRequired message when refusing
}

// PlanUnattendedGate mirrors unattended_gate's held check over a sidecar fixture.
// Does not read disk or raise; held → Held outcome.
func PlanUnattendedGate(name string, installRecord map[string]any) UnattendedGatePlan {
	if HeldWithRef(installRecord) {
		return UnattendedGatePlan{
			Outcome: UnattendedGateHeld,
			Error:   HeldWithRefReason(name),
		}
	}
	return UnattendedGatePlan{Outcome: UnattendedGateReady}
}

// PlanUnattendedSurfaceGate mirrors the returned surface_gate over fixture surfaces.
// Empty delta → ready; non-empty → widening with RepinConsentRequiredMessage (sha "").
// Does not read trees or raise into update.
func PlanUnattendedSurfaceGate(name string, installed, candidate map[string]map[string]struct{}) UnattendedGatePlan {
	delta := SurfaceDelta(installed, candidate)
	if len(delta) == 0 {
		return UnattendedGatePlan{Outcome: UnattendedGateReady}
	}
	return UnattendedGatePlan{
		Outcome: UnattendedGateWidening,
		Error:   RepinConsentRequiredMessage(name, "", delta),
	}
}

// PlanUnattendedGateFull runs held check then optional surface compare (fixtures only).
func PlanUnattendedGateFull(
	name string,
	installRecord map[string]any,
	installed, candidate map[string]map[string]struct{},
	checkSurface bool,
) UnattendedGatePlan {
	plan := PlanUnattendedGate(name, installRecord)
	if plan.Outcome != UnattendedGateReady || !checkSurface {
		return plan
	}
	return PlanUnattendedSurfaceGate(name, installed, candidate)
}

// PythonDependencyReadWarning is _python_dependency_summary's read-failure warning.
func PythonDependencyReadWarning(errText string) string {
	return fmt.Sprintf("Could not read Python dependencies: %s", errText)
}

// PlanPythonDependencySummary mirrors _python_dependency_summary over fixtures.
// readOK=false appends the warning and returns nil deps; otherwise returns a copy
// of requirements. Does not install packages or import declaration modules from disk
// beyond the provided fixture list.
func PlanPythonDependencySummary(requirements []string, readOK bool, errText string, warnings *[]string) []string {
	if !readOK {
		if warnings != nil {
			*warnings = append(*warnings, PythonDependencyReadWarning(errText))
		}
		return nil
	}
	return append([]string{}, requirements...)
}

// DashboardUpdateBusyResult is dashboard_update_user_plugin when the lock is busy.
func DashboardUpdateBusyResult(pluginDirName string) map[string]any {
	return map[string]any{
		"ok":    false,
		"error": PluginUpdateLockBusyError(pluginDirName),
	}
}

// ServeBackendHTTPError formats notify_serve_backend's HTTPError path (code only).
func ServeBackendHTTPError(code int) string {
	return fmt.Sprintf("HTTP %d", code)
}

// ServeBackendExceptionType is notify_serve_backend's Exception path (type name only).
func ServeBackendExceptionType(typeName string) string {
	typeName = strings.TrimSpace(typeName)
	if typeName == "" {
		return "Exception"
	}
	return typeName
}

// PlanServeBackendNotify maps notify_serve_backend outcomes over fixtures.
// noBackend → nil; httpCode>0 → failed with HTTP code; exceptionType set → type name;
// else okPayload is returned as-is (must already be a dict-shaped fixture).
// Never includes response bodies.
func PlanServeBackendNotify(noBackend bool, httpCode int, exceptionType string, okPayload map[string]any) map[string]any {
	if noBackend {
		return nil
	}
	if httpCode > 0 {
		return ServeBackendActivationFailed(ServeBackendHTTPError(httpCode))
	}
	if exceptionType != "" {
		return ServeBackendActivationFailed(ServeBackendExceptionType(exceptionType))
	}
	if okPayload == nil {
		return ServeBackendActivationFailed(InvalidBackendActivationResponse())
	}
	return okPayload
}
