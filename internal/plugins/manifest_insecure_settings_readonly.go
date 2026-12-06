package plugins

import (
	"fmt"
	"strconv"
	"strings"
)

// ManifestVersionError is official manifest_version_error over fixtures.
// runningVersion feeds requires_hermes_error (no version_info probe).
// Returns empty when the manifest is acceptable.
func ManifestVersionError(manifest map[string]any, name, runningVersion string) string {
	if manifest == nil {
		manifest = map[string]any{}
	}
	spec, _ := manifest["requires_hermes"].(string)
	if reason := RequiresHermesError(spec, runningVersion); reason != "" {
		return fmt.Sprintf("Plugin '%s' %s", name, reason)
	}
	raw, has := manifest["manifest_version"]
	if !has || raw == nil {
		return ""
	}
	parsed, ok := parseManifestVersionStrict(raw)
	if !ok {
		return fmt.Sprintf("Plugin '%s' has invalid manifest_version '%v' (expected an integer).", name, raw)
	}
	if parsed > SupportedManifestVersion {
		return fmt.Sprintf(
			"Plugin '%s' requires manifest_version %v, but this installer only supports up to %d.",
			name, raw, SupportedManifestVersion)
	}
	return ""
}

func parseManifestVersionStrict(raw any) (int, bool) {
	// Mirrors Python int(version): bool/float truncate; non-numeric strings fail.
	switch v := raw.(type) {
	case bool:
		if v {
			return 1, true
		}
		return 0, true
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return 0, false
		}
		return n, true
	default:
		return 0, false
	}
}

// CheckManifestVersionError is _check_manifest_version's PluginOperationError text.
// updateCmd is recommended_update_command (fixture; default "hermes update").
func CheckManifestVersionError(manifest map[string]any, name, runningVersion, updateCmd string) string {
	reason := ManifestVersionError(manifest, name, runningVersion)
	if reason == "" {
		return ""
	}
	if updateCmd == "" {
		updateCmd = "hermes update"
	}
	return fmt.Sprintf("%s Run %s to update Hermes.", reason, updateCmd)
}

// IsInsecureCloneURL reports http:// or file:// clone schemes (install/inspect warn).
func IsInsecureCloneURL(gitURL string) bool {
	return strings.HasPrefix(gitURL, "http://") || strings.HasPrefix(gitURL, "file://")
}

// InsecureCloneInstallWarning is cmd_install's insecure/local scheme warning (plain).
func InsecureCloneInstallWarning() string {
	return "Warning: Using insecure/local URL scheme. Consider using https:// or git@ for production installs."
}

// InsecureCloneInspectWarning is inspect_plugin_source's insecure scheme warning text.
func InsecureCloneInspectWarning() string {
	return "This URL uses an insecure or local scheme. Prefer https:// or git@ for production installs."
}

// PlanInsecureCloneWarnings returns install-style and/or inspect-style warnings for a URL.
func PlanInsecureCloneWarnings(gitURL string) (installWarn string, inspectWarns []string) {
	if !IsInsecureCloneURL(gitURL) {
		return "", nil
	}
	return InsecureCloneInstallWarning(), []string{InsecureCloneInspectWarning()}
}

// CloneProgressLine is cmd_install's non-brief clone progress typography (no clone).
func CloneProgressLine(gitURL, subdir string) string {
	extra := ""
	if subdir != "" {
		extra = fmt.Sprintf(" (subdir: %s)", subdir)
	}
	return fmt.Sprintf("Cloning %s%s...", gitURL, extra)
}

// OfferSettings outcomes for PlanOfferSettingsAfterInstall.
const (
	OfferSettingsNoSchema   = "no_schema"
	OfferSettingsPointer    = "pointer"     // brief / noninteractive / no TTY
	OfferSettingsWouldOffer = "would_offer" // would show fields + prompt (no editor)
)

// OfferSettingsChangePointer is the one-line pointer (brief/noninteractive path).
func OfferSettingsChangePointer(pluginName string) string {
	return fmt.Sprintf("Change its settings any time: hermes plugins config %s", pluginName)
}

// OfferSettingsDeclinePointer is the post-decline pointer (interactive No).
func OfferSettingsDeclinePointer(pluginName string) string {
	return fmt.Sprintf("Change them any time: hermes plugins config %s", pluginName)
}

// OfferSettingsHeader is the interactive settings header (no editor).
func OfferSettingsHeader(pluginName string) string {
	return fmt.Sprintf("%s settings:", pluginName)
}

// OfferSettingsStillNeeded is the missing-required line (field names only; no values).
func OfferSettingsStillNeeded(missingNames []string) string {
	return "Still needed: " + strings.Join(missingNames, ", ")
}

// OfferSettingsEditPrompt is the Y/n vs y/N prompt typography (no input).
func OfferSettingsEditPrompt(hasMissingRequired bool) string {
	if hasMissingRequired {
		return "Edit these now? [Y/n]: "
	}
	return "Edit these now? [y/N]: "
}

// OfferSettingsPlan is the fixture plan for offer_settings_after_install.
type OfferSettingsPlan struct {
	Outcome string
	Line    string // pointer line when Outcome is pointer; empty otherwise
}

// PlanOfferSettingsAfterInstall mirrors offer_settings_after_install gates over fixtures.
// hasConfigSchema / foundEntry stand in for schema+entry lookup. brief / nonInteractive /
// isTTY decide the pointer path. Does not open the settings editor, read manifests, or write.
func PlanOfferSettingsAfterInstall(
	pluginName string,
	pluginDirPresent, hasConfigSchema, foundEntry bool,
	brief, nonInteractive, isTTY bool,
) OfferSettingsPlan {
	if !pluginDirPresent || !hasConfigSchema || !foundEntry {
		return OfferSettingsPlan{Outcome: OfferSettingsNoSchema}
	}
	if brief || nonInteractive || !isTTY {
		return OfferSettingsPlan{
			Outcome: OfferSettingsPointer,
			Line:    OfferSettingsChangePointer(pluginName),
		}
	}
	return OfferSettingsPlan{Outcome: OfferSettingsWouldOffer}
}

// PlanOfferSettingsAnswer decides whether the interactive path would open the editor.
// Does not open it. interrupt → decline; missing+empty answer → edit; y/yes → edit.
func PlanOfferSettingsAnswer(answer string, interrupt, hasMissingRequired bool) (wouldEdit bool, declineLine bool) {
	if interrupt {
		return false, true
	}
	a := strings.ToLower(strings.TrimSpace(answer))
	if a == "y" || a == "yes" {
		return true, false
	}
	if hasMissingRequired && a == "" {
		return true, false
	}
	return false, true
}
