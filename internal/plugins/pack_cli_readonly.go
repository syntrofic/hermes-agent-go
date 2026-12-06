package plugins

import (
	"fmt"
)

// PackCLIUsageError is pack_command's unknown-action refuse (plain).
func PackCLIUsageError() string {
	return "Error: Usage: hermes plugins pack {install|export|show}"
}

// PackShowUnresolvedWarning is cmd_pack_show's unresolved-entries notice (plain).
func PackShowUnresolvedWarning(unresolvedCount int) string {
	noun := "entries"
	if unresolvedCount == 1 {
		noun = "entry"
	}
	return fmt.Sprintf(
		"%d %s could not be resolved — install would skip them and exit non-zero.",
		unresolvedCount, noun)
}

// PackShowDryRunFooter is cmd_pack_show's dry-run pointer (plain).
func PackShowDryRunFooter() string {
	return "Dry run only. Install with `hermes plugins pack install ...`."
}

// PlanPackShowTrailingLines mirrors cmd_pack_show's post-review lines over fixtures.
// Does not load_pack, fetch HTTPS, or install. unresolvedCount drives the yellow warning.
func PlanPackShowTrailingLines(unresolvedCount int) []string {
	var lines []string
	if unresolvedCount > 0 {
		lines = append(lines, PackShowUnresolvedWarning(unresolvedCount))
	}
	lines = append(lines, PackShowDryRunFooter())
	return lines
}

// PackInstallNeedsTTYError is cmd_pack_install's non-interactive refuse.
func PackInstallNeedsTTYError() string {
	return "Error: Pack install requires an interactive terminal " +
		"to review and confirm the pack contents (no --yes in v1)."
}

// PackInstallConfirmPrompt is the pack-level y/N question (no TTY input).
func PackInstallConfirmPrompt(pluginCount int, packName string) string {
	return fmt.Sprintf(
		"\nInstall %d plugin(s) from pack '%s'? [y/N] ",
		pluginCount, packName)
}

// PackInstallAbortedMessage is the decline typography (plain).
func PackInstallAbortedMessage() string {
	return "Aborted — nothing installed."
}

// PackInstallAdmit outcomes for PlanPackInstallAdmit.
const (
	PackInstallWouldPrompt = "would_prompt"
	PackInstallNeedsTTY    = "needs_tty"
	PackInstallAborted     = "aborted"
)

// PackInstallAdmitPlan is the fixture plan for cmd_pack_install gates (no install).
type PackInstallAdmitPlan struct {
	Outcome string
	Message string // refuse / abort line when not would_prompt
	Prompt  string // confirm prompt when would_prompt
}

// PlanPackInstallAdmit mirrors cmd_pack_install's TTY + confirm gates over fixtures.
// Does not load_pack, fetch, install, or prompt. isTTY / accepted stand in for the answers.
func PlanPackInstallAdmit(packName string, pluginCount int, isTTY, accepted bool) PackInstallAdmitPlan {
	if !isTTY {
		return PackInstallAdmitPlan{
			Outcome: PackInstallNeedsTTY,
			Message: PackInstallNeedsTTYError(),
		}
	}
	prompt := PackInstallConfirmPrompt(pluginCount, packName)
	if !accepted {
		return PackInstallAdmitPlan{
			Outcome: PackInstallAborted,
			Message: PackInstallAbortedMessage(),
			Prompt:  prompt,
		}
	}
	return PackInstallAdmitPlan{
		Outcome: PackInstallWouldPrompt,
		Prompt:  prompt,
	}
}

// PackInstallSummaryLine is cmd_pack_install's final tally (plain).
func PackInstallSummaryLine(packName string, installed, failed int) string {
	return fmt.Sprintf("Pack '%s': %d installed, %d failed.", packName, installed, failed)
}

// PackInstallFailedRow is one failed install row (plain).
// display and errText must be TESTONLY fixtures — never echo real paths/secrets.
func PackInstallFailedRow(display, errText string) string {
	return fmt.Sprintf("  ✗ %s: %s", display, errText)
}

// PackInstallRestartHintLines are the post-success restart pointers (plain).
func PackInstallRestartHintLines() []string {
	return []string{
		"Restart the gateway for the plugins to take effect:",
		"  hermes gateway restart",
	}
}

// PlanPackInstallResultLines mirrors cmd_pack_install's post-fan-out console lines over fixtures.
// Does not install. failedDisplays/errors are parallel TESTONLY lists.
func PlanPackInstallResultLines(packName string, installed int, failedDisplays, failedErrors []string) []string {
	failed := len(failedDisplays)
	lines := []string{PackInstallSummaryLine(packName, installed, failed)}
	for i := range failedDisplays {
		errText := ""
		if i < len(failedErrors) {
			errText = failedErrors[i]
		}
		lines = append(lines, PackInstallFailedRow(failedDisplays[i], errText))
	}
	if installed > 0 {
		lines = append(lines, PackInstallRestartHintLines()...)
	}
	return lines
}

// PackExportErrorLine is cmd_pack_export's exception typography (plain).
// excText must be a TESTONLY fixture.
func PackExportErrorLine(excText string) string {
	return "Error: Could not export pack: " + excText
}

// PackExportWarningLine is one export warning line (plain).
func PackExportWarningLine(warning string) string {
	return "Warning: " + warning
}

// ToggleNeedsTerminalMessage is cmd_toggle's non-TTY refuse (plain).
func ToggleNeedsTerminalMessage() string {
	return "Interactive mode requires a terminal."
}

// PlanToggleAdmit mirrors cmd_toggle's TTY gate over fixtures.
// Does not open curses UI, discover plugins, or write selection.
func PlanToggleAdmit(isTTY bool) (wouldOpen bool, message string) {
	if !isTTY {
		return false, ToggleNeedsTerminalMessage()
	}
	return true, ""
}

// PluginToggleLabel is cmd_toggle's checkbox label typography over fixtures.
// description/source are TESTONLY; bundled appends " [bundled]".
func PluginToggleLabel(name, description, source string) string {
	label := name
	if description != "" {
		label = name + " — " + description
	}
	if source == "bundled" {
		label += " [bundled]"
	}
	return label
}

// ProviderCategoryNotFoundSuffix is the radio append for an unknown current value.
func ProviderCategoryNotFoundSuffix(current string) string {
	return current + " (not found)"
}

// ProviderCategoryDefaultItem is the first radio choice typography.
func ProviderCategoryDefaultItem(defaultLabel string) string {
	return defaultLabel + " (default)"
}
