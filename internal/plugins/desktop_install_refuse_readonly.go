package plugins

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Official desktop_plugin_halves.TREE_MAX_BYTES (64 MiB).
const DesktopTreeMaxBytes = 64 * 1024 * 1024

// Official desktop_plugin_install.DESKTOP_PLUGINS_DIR name (not a live path).
const DesktopPluginsDirName = "desktop-plugins"

var (
	desktopCommitRE  = regexp.MustCompile(`^[0-9a-f]{40}$`)
	windowsDeviceRE  = regexp.MustCompile(`(?i)^(?:CON|PRN|AUX|NUL|CONIN\$|CONOUT\$|CLOCK\$|COM[0-9¹²³]|LPT[0-9¹²³])$`)
)

// DesktopInstallFailure is desktop_plugin_install._failure.
func DesktopInstallFailure(errorText string) map[string]any {
	return map[string]any{"ok": false, "error": errorText}
}

// InvalidDesktopFolderNameError is _checked_name's refuse (failure_class via PluginOperationError).
func InvalidDesktopFolderNameError(name string) string {
	return fmt.Sprintf(
		"'%s' is not a desktop plugin folder name: it must be a plain folder name, not a path.",
		name)
}

// PlanCheckedDesktopFolderName mirrors _checked_name over fixtures (no mkdir).
// Returns (folder, "") when valid, or ("", refuseError) when refused.
func PlanCheckedDesktopFolderName(name string) (string, string) {
	candidate := strings.TrimSpace(name)
	if candidate == "" ||
		strings.HasPrefix(candidate, ".") ||
		strings.HasSuffix(candidate, ".") ||
		strings.ContainsAny(candidate, `/\:`+"\x00") ||
		hasASCIIControl(candidate) ||
		utf8.RuneCountInString(candidate) > 128 ||
		windowsDeviceRE.MatchString(strings.TrimRight(strings.SplitN(candidate, ".", 2)[0], " ")) {
		return "", InvalidDesktopFolderNameError(name)
	}
	return candidate, ""
}

func hasASCIIControl(s string) bool {
	for _, r := range s {
		if r < 32 {
			return true
		}
	}
	return false
}

// DesktopNeedsReviewedCommitError is install_desktop_plugin's missing/invalid ref refuse.
func DesktopNeedsReviewedCommitError() string {
	return "Installing a desktop plugin needs the commit the install dialog reviewed."
}

// PlanDesktopInstallRefAdmit admits a 40-hex lowercase commit fixture (no clone).
func PlanDesktopInstallRefAdmit(ref string) string {
	sha := strings.ToLower(strings.TrimSpace(ref))
	if !desktopCommitRE.MatchString(sha) {
		return DesktopNeedsReviewedCommitError()
	}
	return ""
}

// DesktopCatalogCommitMovedError is install_desktop_plugin's PluginSourceMoved when head ≠ reviewed.
func DesktopCatalogCommitMovedError() string {
	return "The catalog's reviewed commit changed since the dialog read it; inspect it again."
}

// DesktopNoDesktopHalfError is install when detect_components finds no desktop half.
func DesktopNoDesktopHalfError() string {
	return "This package ships no desktop plugin to install here."
}

// DesktopPluginAlreadyExistsError is the exists+force refuse typography.
func DesktopPluginAlreadyExistsError(folder string) string {
	return fmt.Sprintf(
		"Desktop plugin '%s' already exists. Enable force reinstall to replace it.",
		folder)
}

// DesktopPluginAlreadyExistsResult is the exists envelope ({**_failure(...), "exists": True}).
func DesktopPluginAlreadyExistsResult(folder string) map[string]any {
	out := DesktopInstallFailure(DesktopPluginAlreadyExistsError(folder))
	out["exists"] = true
	return out
}

// DesktopCouldNotInstallOSError is the OSError install envelope.
// excText must be a TESTONLY fixture — never echo real OS paths.
func DesktopCouldNotInstallOSError(excText string) string {
	return "Could not install the desktop plugin: " + excText
}

// DesktopInstallSourceMovedResult wraps a PluginSourceMoved-style desktop install refuse.
func DesktopInstallSourceMovedResult(errorText string) map[string]any {
	out := DesktopInstallFailure(errorText)
	out["source_moved"] = true
	return out
}

// DesktopInstallOKResult is install_desktop_plugin's success envelope over fixtures.
// pathDisplay must be a TESTONLY path fixture — never a real desktop-plugins path.
// Does not clone, mkdir, or publish.
func DesktopInstallOKResult(pluginName, pathDisplay, sha string, pairedWithAgent bool, warnings []string) map[string]any {
	w := warnings
	if w == nil {
		w = []string{}
	}
	return map[string]any{
		"ok":                true,
		"plugin_name":       pluginName,
		"path":              pathDisplay,
		"sha":               sha,
		"paired_with_agent": pairedWithAgent,
		"warnings":          append([]string{}, w...),
	}
}

// DesktopTreeContainsLinkError is check_desktop_tree's symlink refuse.
// relDisplay must be a TESTONLY relative path fixture — never echo real paths.
func DesktopTreeContainsLinkError(relDisplay string) string {
	return fmt.Sprintf(
		"The desktop plugin contains a link (%s); links are not installed.",
		relDisplay)
}

// DesktopTreeTooLargeError is check_desktop_tree's size refuse.
func DesktopTreeTooLargeError() string {
	return fmt.Sprintf(
		"The desktop plugin is larger than %d MB.",
		DesktopTreeMaxBytes/(1024*1024))
}

// PlanDesktopTreeAdmit mirrors check_desktop_tree over fixtures (no walk / no publish).
// hasLinkAtRel non-empty → link refuse; totalBytes > DesktopTreeMaxBytes → size refuse.
func PlanDesktopTreeAdmit(hasLinkAtRel string, totalBytes int64) string {
	if hasLinkAtRel != "" {
		return DesktopTreeContainsLinkError(hasLinkAtRel)
	}
	if totalBytes > DesktopTreeMaxBytes {
		return DesktopTreeTooLargeError()
	}
	return ""
}

// DesktopRemoveLinkedRefuse is remove_desktop_plugin's symlink refuse.
func DesktopRemoveLinkedRefuse(folder string) string {
	return fmt.Sprintf(
		"'%s' is linked from somewhere else on this host; remove that link where it lives.",
		folder)
}

// DesktopRemoveNotInstalledError is remove_desktop_plugin's missing-dir refuse.
func DesktopRemoveNotInstalledError(folder string) string {
	return fmt.Sprintf("No desktop plugin named '%s' is installed.", folder)
}

// DesktopRemovePairedHalfRefuse is remove when package marker present and !force.
func DesktopRemovePairedHalfRefuse(folder string) string {
	return fmt.Sprintf(
		"'%s' is the desktop half of an agent plugin — uninstall that plugin instead.",
		folder)
}

// DesktopCouldNotRemoveOSError is remove's OSError envelope text.
// excText must be a TESTONLY fixture.
func DesktopCouldNotRemoveOSError(excText string) string {
	return "Could not remove the desktop plugin: " + excText
}

// DesktopRemoveOKResult is remove_desktop_plugin's success envelope over fixtures.
// pathDisplay must be TESTONLY. unpairedFrom may be empty (nil in JSON when no marker package).
// Does not delete trees.
func DesktopRemoveOKResult(pluginName, pathDisplay, unpairedFrom string) map[string]any {
	var unpaired any
	if unpairedFrom != "" {
		unpaired = unpairedFrom
	}
	return map[string]any{
		"ok":            true,
		"plugin_name":   pluginName,
		"path":          pathDisplay,
		"unpaired_from": unpaired,
	}
}

// AutoUpdateStateFixture is official auto_update_state shape over fixtures (no config read/write).
func AutoUpdateStateFixture(autoApply bool, checkHours float64) map[string]any {
	return map[string]any{
		"auto_apply":  autoApply,
		"check_hours": checkHours,
	}
}

// PlanSetAutoUpdate mirrors set_auto_update's admit over fixtures.
// managed → ManagedAutoUpdateRefuse (no write). Otherwise returns the would-be state.
func PlanSetAutoUpdate(enabled, managed bool, checkHours float64) (state map[string]any, refuse string) {
	if managed {
		return nil, ManagedAutoUpdateRefuse()
	}
	return AutoUpdateStateFixture(enabled, checkHours), ""
}
