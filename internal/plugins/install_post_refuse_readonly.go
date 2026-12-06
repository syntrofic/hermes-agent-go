package plugins

import "fmt"

// NoDepsSkippingConsentLine is install's --no-deps skip typography (plain; no enable).
func NoDepsSkippingConsentLine() string {
	return "--no-deps: skipping dependency consent; the plugin stays disabled."
}

// PluginUnavailableError is _check_app_availability's load-agent-plugin refuse
// (failure_class manifest_invalid). excText must be a TESTONLY fixture.
func PluginUnavailableError(pluginName, excText string) string {
	return fmt.Sprintf("Plugin '%s' is unavailable: %s.", pluginName, excText)
}

// CantInstallPluginError is _check_app_availability's incompatible-app refuse
// (failure_class incompatible). reason must be a TESTONLY fixture — never echo secrets.
func CantInstallPluginError(pluginName, reason string) string {
	return fmt.Sprintf("Can't install plugin '%s': %s", pluginName, reason)
}

// PluginNotPublishedError is install-core's publish_plugin failure
// (failure_class from _publish_failure_class). excText must be TESTONLY.
func PluginNotPublishedError(pluginName, excText string) string {
	return fmt.Sprintf("Plugin '%s' was not published: %s", pluginName, excText)
}

// CouldNotPreparePluginDepsError is enable-path deps prepare refuse typography.
// excText must be a TESTONLY fixture — never echo real paths or secrets.
func CouldNotPreparePluginDepsError(name, excText string) string {
	return fmt.Sprintf("Could not prepare %s's dependencies: %s", name, excText)
}

// EnablePluginNowPrompt is the interactive enable question (no TTY / no input).
func EnablePluginNowPrompt(installedName string) string {
	return fmt.Sprintf("  Enable '%s' now? [y/N]: ", installedName)
}

// EnableMemoryProviderNowPrompt is the memory-provider enable question (no TTY).
func EnableMemoryProviderNowPrompt(installedName string) string {
	return fmt.Sprintf("  Use '%s' as the memory provider now? [y/N]: ", installedName)
}

// PlanInstallEnablePrompt picks the enable prompt over fixtures (no ask / no write).
func PlanInstallEnablePrompt(installedName string, isMemoryProvider bool) string {
	if isMemoryProvider {
		return EnableMemoryProviderNowPrompt(installedName)
	}
	return EnablePluginNowPrompt(installedName)
}

// InstallPostEnable outcomes for PlanInstallPostEnableGate.
const (
	InstallPostNoDepsSkip    = "no_deps_skip"
	InstallPostWouldPrompt   = "would_prompt"
	InstallPostAlreadyActive = "already_active"
	InstallPostForceEnable   = "force_enable" // enable=true fixture, no prompt
	InstallPostForceDisable  = "force_disable"
)

// InstallPostEnablePlan is the fixture gate after publish (no enable / no deps install).
type InstallPostEnablePlan struct {
	Outcome      string
	ShouldEnable bool
	Lines        []string
}

// PlanInstallPostEnableGate mirrors the no_deps / enable / already_active decision
// over fixtures. Does not ask TTY, write config, or install deps.
// enableTri: nil → ask (when TTY+not active); true/false → forced.
func PlanInstallPostEnableGate(noDeps bool, enableTri *bool, alreadyActive, isTTY, isMemoryProvider bool, installedName string) InstallPostEnablePlan {
	if noDeps {
		return InstallPostEnablePlan{
			Outcome:      InstallPostNoDepsSkip,
			ShouldEnable: false,
			Lines:        []string{NoDepsSkippingConsentLine()},
		}
	}
	if alreadyActive {
		return InstallPostEnablePlan{Outcome: InstallPostAlreadyActive, ShouldEnable: false}
	}
	if enableTri != nil {
		if *enableTri {
			return InstallPostEnablePlan{Outcome: InstallPostForceEnable, ShouldEnable: true}
		}
		return InstallPostEnablePlan{Outcome: InstallPostForceDisable, ShouldEnable: false}
	}
	if !isTTY {
		return InstallPostEnablePlan{Outcome: InstallPostForceDisable, ShouldEnable: false}
	}
	return InstallPostEnablePlan{
		Outcome:      InstallPostWouldPrompt,
		ShouldEnable: false, // prompt not answered in fixture plan
		Lines:        []string{PlanInstallEnablePrompt(installedName, isMemoryProvider)},
	}
}
