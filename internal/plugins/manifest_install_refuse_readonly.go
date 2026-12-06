package plugins

import (
	"fmt"
	"runtime"
)

// CouldNotReadPluginManifestError is _read_manifest_for_install's YAML load refuse
// (failure_class manifest_invalid). manifestDisplay and excText must be TESTONLY fixtures —
// never pass real absolute paths or secrets.
func CouldNotReadPluginManifestError(manifestDisplay, excText string) string {
	return fmt.Sprintf("Could not read plugin manifest %s: %s", manifestDisplay, excText)
}

// PluginManifestMustBeMappingError is the non-mapping native manifest refuse.
// manifestDisplay must be a TESTONLY fixture path/name.
func PluginManifestMustBeMappingError(manifestDisplay string) string {
	return fmt.Sprintf("Plugin manifest must be a mapping: %s", manifestDisplay)
}

// PortablePluginManifestValidationFailedError is the portable-manifest load refuse.
// excText must be a TESTONLY fixture.
func PortablePluginManifestValidationFailedError(excText string) string {
	return fmt.Sprintf("Portable plugin manifest validation failed: %s", excText)
}

// InstalledFileNotReadableError is _ensure_tree_readable's permission refuse
// (failure_class permission). relDisplay and pluginsDirDisplay must be TESTONLY fixtures —
// never echo real absolute paths. fixHint empty → platform default (chmod / icacls template).
func InstalledFileNotReadableError(relDisplay, errText, pluginsDirDisplay, fixHint string) string {
	if fixHint == "" {
		if runtime.GOOS == "windows" {
			fixHint = fmt.Sprintf(`icacls "%s" /grant:r "%%USERNAME%%":(OI)(CI)F /T`, pluginsDirDisplay)
		} else {
			fixHint = fmt.Sprintf("chmod -R u+rX %s", pluginsDirDisplay)
		}
	}
	return fmt.Sprintf(
		"Installed file %s is not readable (%s); nothing was installed. "+
			"Fix permissions on %s (e.g. `%s`) and retry.",
		relDisplay, errText, pluginsDirDisplay, fixHint)
}

// InvalidLookingPluginWarning is cmd_install's post-install looks-like warning (plain).
func InvalidLookingPluginWarning(installedName string) string {
	return fmt.Sprintf(
		"Warning: %s doesn't contain plugin.yaml, plugin.json, or __init__.py. "+
			"It may not be a valid Hermes plugin.",
		installedName)
}

// ReadManifestForInstall outcomes for PlanReadManifestForInstall.
const (
	ReadManifestNativeOK     = "native_ok"
	ReadManifestNativeBad    = "native_unreadable"
	ReadManifestNativeNotMap = "native_not_mapping"
	ReadManifestPortableFail = "portable_fail"
	ReadManifestEmpty        = "empty" // no native, no portable
)

// ReadManifestForInstallPlan is the fixture plan for _read_manifest_for_install (no disk read).
type ReadManifestForInstallPlan struct {
	Outcome string
	Message string
}

// PlanReadManifestForInstall mirrors _read_manifest_for_install early refuses over fixtures.
// Does not open files or parse YAML/JSON. Flags are caller-supplied TESTONLY outcomes.
func PlanReadManifestForInstall(
	hasNative bool,
	nativeLoadOK bool,
	nativeIsMap bool,
	hasPortable bool,
	portableLoadOK bool,
	manifestDisplay, loadErr, portableErr string,
) ReadManifestForInstallPlan {
	if hasNative {
		if !nativeLoadOK {
			return ReadManifestForInstallPlan{
				Outcome: ReadManifestNativeBad,
				Message: CouldNotReadPluginManifestError(manifestDisplay, loadErr),
			}
		}
		if !nativeIsMap {
			return ReadManifestForInstallPlan{
				Outcome: ReadManifestNativeNotMap,
				Message: PluginManifestMustBeMappingError(manifestDisplay),
			}
		}
		return ReadManifestForInstallPlan{Outcome: ReadManifestNativeOK}
	}
	if !hasPortable {
		return ReadManifestForInstallPlan{Outcome: ReadManifestEmpty}
	}
	if !portableLoadOK {
		return ReadManifestForInstallPlan{
			Outcome: ReadManifestPortableFail,
			Message: PortablePluginManifestValidationFailedError(portableErr),
		}
	}
	return ReadManifestForInstallPlan{Outcome: ReadManifestNativeOK} // portable ok → same success kind
}
