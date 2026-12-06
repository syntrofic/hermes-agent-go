package plugins

import (
	"fmt"
	"html"
	"path"
	"strings"
)

// ExampleFileFixture is one *.example entry for PlanCopyExampleFiles (no copy).
type ExampleFileFixture struct {
	ExampleName string // e.g. config.yaml.example
	DestExists  bool   // real_path.exists()
	CopyError   string // non-empty → Failed to copy warning (TESTONLY OSError text)
}

// ExampleFileRealName is official example_file.stem (strip final suffix).
func ExampleFileRealName(exampleName string) string {
	return strings.TrimSuffix(exampleName, path.Ext(exampleName))
}

// IsExampleFilename reports whether name ends with .example (basename).
func IsExampleFilename(name string) bool {
	return strings.HasSuffix(name, ".example")
}

// CopyExampleCreatedLine is the success typography after copy2 (no copy).
func CopyExampleCreatedLine(realName, exampleName string) string {
	return fmt.Sprintf("  Created %s from %s", realName, exampleName)
}

// CopyExampleFailedWarning is the OSError warning typography (no copy).
// errText must be a TESTONLY fixture — never echo real paths/secrets.
func CopyExampleFailedWarning(exampleName, errText string) string {
	return fmt.Sprintf("Warning: Failed to copy %s: %s", exampleName, errText)
}

// CopyExamplePlanLine is one planned console line (empty = skipped because dest exists).
type CopyExamplePlanLine struct {
	Skipped bool
	Line    string
}

// PlanCopyExampleFiles mirrors _copy_example_files over fixtures.
// Does not copy, mkdir, or overwrite. DestExists → skip; CopyError → warning;
// else created line (would_copy).
func PlanCopyExampleFiles(files []ExampleFileFixture) []CopyExamplePlanLine {
	var out []CopyExamplePlanLine
	for _, f := range files {
		if !IsExampleFilename(f.ExampleName) {
			continue
		}
		realName := ExampleFileRealName(f.ExampleName)
		if f.DestExists {
			out = append(out, CopyExamplePlanLine{Skipped: true})
			continue
		}
		if f.CopyError != "" {
			out = append(out, CopyExamplePlanLine{
				Line: CopyExampleFailedWarning(f.ExampleName, f.CopyError),
			})
			continue
		}
		out = append(out, CopyExamplePlanLine{
			Line: CopyExampleCreatedLine(realName, f.ExampleName),
		})
	}
	return out
}

// AfterInstall outcomes for PlanDisplayAfterInstall.
const (
	AfterInstallBriefSkip   = "brief_skip"
	AfterInstallShowFile    = "show_file"
	AfterInstallDefaultPanel = "default_panel"
)

// AfterInstallDefaultTitle is the default panel title when no after-install.md.
const AfterInstallDefaultTitle = "✓ Installed"

// AfterInstallDefaultBody is the default panel body (plain, no Rich).
// pluginDirDisplay must be a TESTONLY label — do not pass real home paths into reports.
func AfterInstallDefaultBody(identifier, pluginDirDisplay string) string {
	return fmt.Sprintf("Plugin installed: %s\nLocation: %s", identifier, pluginDirDisplay)
}

// AfterInstallFileName is the conventional after-install.md basename.
const AfterInstallFileName = "after-install.md"

// DisplayAfterInstallPlan is the fixture plan for _display_after_install.
type DisplayAfterInstallPlan struct {
	Outcome string
	Title   string // empty when showing markdown file
	Body    string // empty for show_file (body would be file contents — not loaded here)
}

// PlanDisplayAfterInstall mirrors _display_after_install over fixtures.
// Does not read after-install.md contents or print panels. brief+!exists → skip;
// exists → show_file; else default panel typography.
func PlanDisplayAfterInstall(identifier, pluginDirDisplay string, brief, afterInstallExists bool) DisplayAfterInstallPlan {
	if brief && !afterInstallExists {
		return DisplayAfterInstallPlan{Outcome: AfterInstallBriefSkip}
	}
	if afterInstallExists {
		return DisplayAfterInstallPlan{Outcome: AfterInstallShowFile}
	}
	return DisplayAfterInstallPlan{
		Outcome: AfterInstallDefaultPanel,
		Title:   AfterInstallDefaultTitle,
		Body:    AfterInstallDefaultBody(identifier, pluginDirDisplay),
	}
}

// DashboardAfterInstallPath is the dashboard payload field: path if exists else null.
// Returns empty string for null. pathDisplay is a TESTONLY fixture path.
func DashboardAfterInstallPath(exists bool, pathDisplay string) string {
	if !exists {
		return ""
	}
	return pathDisplay
}

// ProviderPluginsFolderName is official _PROVIDER_PLUGINS_FOLDER.
const ProviderPluginsFolderName = "model-providers"

// IsProviderPluginsFolderName reports casefold match to the reserved folder.
func IsProviderPluginsFolderName(pluginName string) bool {
	return strings.EqualFold(pluginName, ProviderPluginsFolderName)
}

// RefuseProviderPluginsFolderError is _refuse_provider_plugins_folder_name typography.
func RefuseProviderPluginsFolderError(pluginName string) string {
	return fmt.Sprintf(
		"Invalid plugin name '%s': %s is the folder Hermes reserves for provider plugins and "+
			"cannot be used as a plugin's own name. Change the name in the plugin's manifest to install it.",
		pluginName, ProviderPluginsFolderName)
}

// PlanRefuseProviderPluginsFolder admits or refuses over fixtures.
// priorSourceMatch=true when target is dir and prior.source == source (re-clone allowed).
// Returns empty when allowed; else refuse error. No install / no mkdir.
func PlanRefuseProviderPluginsFolder(pluginName string, isDir, priorSourceMatch bool) string {
	if !IsProviderPluginsFolderName(pluginName) {
		return ""
	}
	if isDir && priorSourceMatch {
		return ""
	}
	return RefuseProviderPluginsFolderError(pluginName)
}

// PluginOutsideLinkError is _require_installed_plugin's symlink/junction refuse.
// name and realPathDisplay are fixtures; realPathDisplay must be TESTONLY — reports
// must not echo real home paths. Plain text (Rich markers stripped).
func PluginOutsideLinkError(name, realPathDisplay string) string {
	return fmt.Sprintf(
		"Error: Plugin '%s' is a link to %s, outside the plugins directory, and Hermes does not "+
			"change files there. Pull updates in that checkout, or delete the link to remove the plugin.",
		html.EscapeString(name), html.EscapeString(realPathDisplay))
}

// SanitizePluginNameErrorLine wraps a SanitizePluginName error as CLI Error: line (plain).
func SanitizePluginNameErrorLine(err error) string {
	if err == nil {
		return ""
	}
	return "Error: " + err.Error()
}
