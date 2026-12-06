package plugins

import (
	"fmt"
)

// ConsentRefusal carries user-facing text + failure_class (official _ConsentRefusal).
type ConsentRefusal struct {
	Text         string
	FailureClass string
}

func (c ConsentRefusal) String() string { return c.Text }

// ConsentRefusalInvalidDeclaration is the read_python_declaration failure reason.
func ConsentRefusalInvalidDeclaration(errText string) ConsentRefusal {
	return ConsentRefusal{
		Text:         fmt.Sprintf("invalid Python dependency declaration: %s", errText),
		FailureClass: "manifest_invalid",
	}
}

// ConsentRefusalNonInteractive is the non-TTY skip reason.
func ConsentRefusalNonInteractive() ConsentRefusal {
	return ConsentRefusal{
		Text:         "dependency install skipped (non-interactive)",
		FailureClass: "non_interactive",
	}
}

// ConsentRefusalDeclined is the interactive No reason.
func ConsentRefusalDeclined() ConsentRefusal {
	return ConsentRefusal{
		Text:         "dependency install declined",
		FailureClass: "deps_declined",
	}
}

// ConsentPythonDepsHeader is _consent_python_deps' intro line (plain).
func ConsentPythonDepsHeader(pluginName string) string {
	if pluginName == "" {
		pluginName = "this plugin"
	}
	return fmt.Sprintf("%s declares Python dependencies:", pluginName)
}

// ConsentPythonDepsBullet formats one dep line. dep must be a TESTONLY requirement
// string (name/spec only) — never echo credentials.
func ConsentPythonDepsBullet(dep string) string {
	return "  - " + dep
}

// ConsentPythonDepsPyprojectPlaceholder when deps tuple is empty but has_python.
func ConsentPythonDepsPyprojectPlaceholder() string {
	return "  - (declared in its pyproject.toml)"
}

// ConsentPythonDepsAssumeYesLine is the --yes-deps confirmation typography.
func ConsentPythonDepsAssumeYesLine() string {
	return "Consent given up front — preparing them without prompting."
}

// ConsentPythonDepsNonInteractiveSkip is the non-TTY skip typography.
func ConsentPythonDepsNonInteractiveSkip() string {
	return "Non-interactive install — skipping dependency install. " +
		"Run `hermes plugins enable` when ready to prepare them."
}

// ConsentPythonDepsDeclinedSkip is the interactive decline typography.
func ConsentPythonDepsDeclinedSkip() string {
	return "Skipped — run `hermes plugins enable` when ready to prepare them."
}

// ConsentPythonDepsPrompt is the y/N question (no input).
func ConsentPythonDepsPrompt() string {
	return "  Prepare these with Hermes through PM now? [y/N]: "
}

// ConsentPythonDepsPlan is the fixture result of _consent_python_deps (no install).
type ConsentPythonDepsPlan struct {
	Consented bool
	Refusal   *ConsentRefusal // nil when consented
	Lines     []string        // console lines that would print (plain)
}

// PlanConsentPythonDeps mirrors _consent_python_deps over fixtures.
// Does not install packages, call PM, or prompt TTY. assumeYes / isTTY / accepted
// stand in for --yes-deps and the y/N answer.
func PlanConsentPythonDeps(pluginName string, deps []string, assumeYes, isTTY, accepted bool) ConsentPythonDepsPlan {
	lines := []string{ConsentPythonDepsHeader(pluginName)}
	if len(deps) > 0 {
		for _, d := range deps {
			lines = append(lines, ConsentPythonDepsBullet(d))
		}
	} else {
		lines = append(lines, ConsentPythonDepsPyprojectPlaceholder())
	}
	if assumeYes {
		lines = append(lines, ConsentPythonDepsAssumeYesLine())
		return ConsentPythonDepsPlan{Consented: true, Lines: lines}
	}
	if !isTTY {
		lines = append(lines, ConsentPythonDepsNonInteractiveSkip())
		ref := ConsentRefusalNonInteractive()
		return ConsentPythonDepsPlan{Consented: false, Refusal: &ref, Lines: lines}
	}
	if !accepted {
		lines = append(lines, ConsentPythonDepsDeclinedSkip())
		ref := ConsentRefusalDeclined()
		return ConsentPythonDepsPlan{Consented: false, Refusal: &ref, Lines: lines}
	}
	return ConsentPythonDepsPlan{Consented: true, Lines: lines}
}

// NodeDepsHeader is the package.json consent intro (plain).
func NodeDepsHeader(pluginName string) string {
	if pluginName == "" {
		pluginName = "this plugin"
	}
	return fmt.Sprintf("%s declares Node dependencies (package.json).", pluginName)
}

// NodeDepsPrompt is the node_modules y/N question (no input / no npm).
func NodeDepsPrompt() string {
	return "  Install them into the plugin's own node_modules now? [y/N]: "
}

// NodeDepsSkippedLine is the decline typography for Node deps.
func NodeDepsSkippedLine() string {
	return "Skipped Node deps — run `hermes plugins install` again to retry."
}

// NodeDepsWarningLine is the install_node_sidecar failure warning (plain).
// reason must be a TESTONLY fixture — never echo real paths.
func NodeDepsWarningLine(reason string) string {
	return "⚠ Node deps: " + reason
}

// InspectFailurePayload is official _failure shape (no clone).
func InspectFailurePayload(errorText string, warnings []string, insecure bool) map[string]any {
	w := warnings
	if w == nil {
		w = []string{}
	}
	return map[string]any{
		"ok":       false,
		"agent":    false,
		"desktop":  false,
		"warnings": append([]string{}, w...),
		"insecure": insecure,
		"error":    errorText,
	}
}

// InspectSuccessPayload is the ok:true inspect result shape over fixtures (no clone).
// sha/agentName/desktopName are TESTONLY fixtures.
func InspectSuccessPayload(
	agent, desktop bool,
	agentName, desktopName, sha string,
	warnings []string,
	insecure bool,
) map[string]any {
	w := warnings
	if w == nil {
		w = []string{}
	}
	out := map[string]any{
		"ok":       true,
		"agent":    agent,
		"desktop":  desktop,
		"sha":      sha,
		"warnings": append([]string{}, w...),
		"insecure": insecure,
	}
	if agentName != "" {
		out["agent_name"] = agentName
	}
	if desktop {
		if desktopName == "" {
			out["desktop_name"] = nil
		} else {
			out["desktop_name"] = desktopName
		}
	} else {
		out["desktop_name"] = nil
	}
	return out
}

// PlanInspectSourceEarly mirrors inspect_plugin_source early refuses over fixtures.
// Does not clone or fetch catalog live. catalogMissing / resolveErr / removedErr /
// noArtifacts drive failure paths; otherwise returns success with insecure warnings
// derived from gitURL.
func PlanInspectSourceEarly(
	gitURL string,
	catalogMissing bool,
	catalogName string,
	resolveErr, removedErr string,
	agent, desktop bool,
	agentName, desktopName, sha string,
	noArtifacts bool,
) map[string]any {
	if catalogMissing {
		return InspectFailurePayload(
			fmt.Sprintf("'%s' is not in the Hermes plugin catalog.", catalogName), nil, false)
	}
	if resolveErr != "" {
		return InspectFailurePayload(resolveErr, nil, false)
	}
	insecure := IsInsecureCloneURL(gitURL)
	var warnings []string
	if insecure {
		warnings = []string{InsecureCloneInspectWarning()}
	}
	if removedErr != "" {
		return InspectFailurePayload(removedErr, warnings, insecure)
	}
	if noArtifacts || (!agent && !desktop) {
		return InspectFailurePayload(
			"No agent or desktop plugin artifacts found in this repository.", warnings, insecure)
	}
	return InspectSuccessPayload(agent, desktop, agentName, desktopName, sha, warnings, insecure)
}

// PlanOfferSettingsPanelLines builds the interactive offer panel lines over field
// fixtures (uses DisplayValue / SettingsFieldRow — secrets only as set/not set).
// Does not open the editor or write settings.
func PlanOfferSettingsPanelLines(pluginName string, fields []map[string]any) []string {
	lines := []string{OfferSettingsHeader(pluginName)}
	for _, f := range fields {
		lines = append(lines, "  "+SettingsFieldRow(f))
	}
	missing := MissingRequiredLabels(fields)
	if len(missing) > 0 {
		lines = append(lines, OfferSettingsStillNeeded(missing))
	}
	lines = append(lines, OfferSettingsEditPrompt(len(missing) > 0))
	return lines
}
