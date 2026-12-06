package plugins

import (
	"strings"
	"testing"
)

func TestManifestInstallRefuseTypography(t *testing.T) {
	read := CouldNotReadPluginManifestError("TESTONLY-plugin.yaml", "TESTONLY-yaml-err")
	if read != "Could not read plugin manifest TESTONLY-plugin.yaml: TESTONLY-yaml-err" {
		t.Fatalf("%q", read)
	}
	mp := PluginManifestMustBeMappingError("TESTONLY-plugin.yaml")
	if mp != "Plugin manifest must be a mapping: TESTONLY-plugin.yaml" {
		t.Fatalf("%q", mp)
	}
	port := PortablePluginManifestValidationFailedError("TESTONLY-portable-err")
	if port != "Portable plugin manifest validation failed: TESTONLY-portable-err" {
		t.Fatalf("%q", port)
	}
	perm := InstalledFileNotReadableError(
		"TESTONLY/file.py", "TESTONLY-EACCES", "/tmp/TESTONLY-plugins", "chmod -R u+rX /tmp/TESTONLY-plugins")
	if !strings.Contains(perm, "Installed file TESTONLY/file.py is not readable (TESTONLY-EACCES)") ||
		!strings.Contains(perm, "nothing was installed") ||
		!strings.Contains(perm, "Fix permissions on /tmp/TESTONLY-plugins") ||
		!strings.Contains(perm, "`chmod -R u+rX /tmp/TESTONLY-plugins`") {
		t.Fatalf("%q", perm)
	}
	warn := InvalidLookingPluginWarning("TESTONLY-p")
	if !strings.HasPrefix(warn, "Warning: TESTONLY-p doesn't contain plugin.yaml") ||
		!strings.Contains(warn, "may not be a valid Hermes plugin") {
		t.Fatalf("%q", warn)
	}
}

func TestPlanReadManifestForInstall(t *testing.T) {
	ok := PlanReadManifestForInstall(true, true, true, false, false, "TESTONLY.yaml", "", "")
	if ok.Outcome != ReadManifestNativeOK || ok.Message != "" {
		t.Fatalf("%+v", ok)
	}
	bad := PlanReadManifestForInstall(true, false, false, false, false, "TESTONLY.yaml", "TESTONLY-err", "")
	if bad.Outcome != ReadManifestNativeBad ||
		bad.Message != CouldNotReadPluginManifestError("TESTONLY.yaml", "TESTONLY-err") {
		t.Fatalf("%+v", bad)
	}
	notMap := PlanReadManifestForInstall(true, true, false, false, false, "TESTONLY.yaml", "", "")
	if notMap.Outcome != ReadManifestNativeNotMap {
		t.Fatalf("%+v", notMap)
	}
	empty := PlanReadManifestForInstall(false, false, false, false, false, "", "", "")
	if empty.Outcome != ReadManifestEmpty {
		t.Fatalf("%+v", empty)
	}
	pfail := PlanReadManifestForInstall(false, false, false, true, false, "", "", "TESTONLY-p")
	if pfail.Outcome != ReadManifestPortableFail ||
		pfail.Message != PortablePluginManifestValidationFailedError("TESTONLY-p") {
		t.Fatalf("%+v", pfail)
	}
	pok := PlanReadManifestForInstall(false, false, false, true, true, "", "", "")
	if pok.Outcome != ReadManifestNativeOK {
		t.Fatalf("%+v", pok)
	}
}
