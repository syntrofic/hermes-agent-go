package plugins

import "fmt"

// InstallPhase IDs from official hermes_cli.plugin_install_phase.InstallPhase (stdlib enum).
const (
	InstallPhaseDownloading    = "downloading"
	InstallPhasePythonPackages = "python_packages"
	InstallPhaseLoadingTools   = "loading_tools"
)

// ValidInstallPhase reports whether s is an official InstallPhase id.
func ValidInstallPhase(s string) bool {
	switch s {
	case InstallPhaseDownloading, InstallPhasePythonPackages, InstallPhaseLoadingTools:
		return true
	default:
		return false
	}
}

// AlreadyExistsPluginError is install-core's force-required refuse (failure_class already_installed).
// hermesCmd defaults to "hermes" when empty (official cli_command_name).
func AlreadyExistsPluginError(pluginName, hermesCmd string) string {
	if hermesCmd == "" {
		hermesCmd = "hermes"
	}
	return fmt.Sprintf(
		"Plugin '%s' already exists. Use force reinstall or run `%s plugins update %s`.",
		pluginName, hermesCmd, pluginName)
}

// AlreadyPinnedPluginError is install-core's pinned-without--ref refuse (already_installed).
func AlreadyPinnedPluginError(pluginName string) string {
	return fmt.Sprintf(
		"Plugin '%s' is pinned. Reinstall it with an explicit "+
			"--ref <40-character commit SHA> to change its source or revision.",
		pluginName)
}

// NoDepsActiveReplaceError is --no-deps against an active plugin (already_installed).
func NoDepsActiveReplaceError() string {
	return "--no-deps cannot replace an active plugin. Retry without --no-deps; " +
		"PM must prepare its dependencies before publication."
}

// EnableRefusedErrorText is _enable_placed's error field prefix (no admission write).
func EnableRefusedErrorText(excText string) string {
	return "enable refused: " + excText
}

// EnableRefusedResult is _enable_placed's refusal envelope over fixtures.
// raced marks SelectionRaced. Does not enable, admit, or install packages.
func EnableRefusedResult(pluginName, excText string, raced bool) map[string]any {
	out := map[string]any{
		"ok":          false,
		"error":       EnableRefusedErrorText(excText),
		"plugin_name": pluginName,
		"enabled":     false,
	}
	if raced {
		out["raced"] = true
	}
	return out
}

// EnablePlacedOKResult is _enable_placed's success shape ({"enabled": bool} only).
func EnablePlacedOKResult(enabled bool) map[string]any {
	return map[string]any{"enabled": enabled}
}

// DashboardInstallOKResult is dashboard_install_plugin's success envelope over fixtures.
// missingEnvNames are env KEY names only (never values). afterInstallPath must be empty or a
// TESTONLY path fixture — never a real after-install.md read. knownIssues are raw catalog
// strings (informational). keptDisabled adds kept_disabled when true (unattended + disabled).
// activated may carry gateway_reloaded / activation / restart_required fixtures; nil skips.
func DashboardInstallOKResult(
	pluginName string,
	warnings, pythonDeps, missingEnvNames, knownIssues []string,
	afterInstallPath string,
	enabled, keptDisabled bool,
	activated map[string]any,
) map[string]any {
	w := warnings
	if w == nil {
		w = []string{}
	}
	deps := pythonDeps
	if deps == nil {
		deps = []string{}
	}
	missing := missingEnvNames
	if missing == nil {
		missing = []string{}
	}
	issues := knownIssues
	if issues == nil {
		issues = []string{}
	}
	var after any
	if afterInstallPath != "" {
		after = afterInstallPath
	}
	out := map[string]any{
		"ok":                  true,
		"plugin_name":         pluginName,
		"warnings":            append([]string{}, w...),
		"python_dependencies": append([]string{}, deps...),
		"missing_env":         append([]string{}, missing...),
		"after_install_path":  after,
		"enabled":             enabled,
		"known_issues":        append([]string{}, issues...),
	}
	if keptDisabled {
		out["kept_disabled"] = true
	}
	for k, v := range activated {
		out[k] = v
	}
	return out
}

// DashboardUpdateScanBlockedResult is _dashboard_update_locked's scan-blocked envelope
// (scan_blocked_result + name). Findings assert pattern_id only — never echo descriptions.
func DashboardUpdateScanBlockedResult(name, errorText, verdict string, findings []ScanFindingFixture) map[string]any {
	out := ScanBlockedResult(errorText, verdict, findings)
	out["name"] = name
	return out
}

// ConsentRequiredWithDeltaLines is dashboard_update's widened-pin refuse including delta_lines
// (official surface_delta_lines). Builds on ConsentRequiredResult without mutating callers that
// pass nil delta.
func ConsentRequiredWithDeltaLines(errorText, name, sha string, delta map[string][]string) map[string]any {
	out := ConsentRequiredResult(errorText, name, sha, delta)
	if delta != nil {
		out["delta_lines"] = SurfaceDeltaLines(delta)
	}
	return out
}
