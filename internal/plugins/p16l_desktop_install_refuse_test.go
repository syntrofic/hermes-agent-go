package plugins

import (
	"strings"
	"testing"
)

func TestPlanCheckedDesktopFolderName(t *testing.T) {
	ok, err := PlanCheckedDesktopFolderName("TESTONLY-desk")
	if err != "" || ok != "TESTONLY-desk" {
		t.Fatalf("%q %q", ok, err)
	}
	for _, bad := range []string{
		"", ".hidden", "trail.", "a/b", `a\b`, "a:b", "CON", "com1", "AUX.txt",
	} {
		_, err := PlanCheckedDesktopFolderName(bad)
		if err == "" || !strings.Contains(err, "not a desktop plugin folder name") {
			t.Fatalf("bad %q → %q", bad, err)
		}
	}
	// control char
	_, err = PlanCheckedDesktopFolderName("a\x01b")
	if err == "" {
		t.Fatal("control")
	}
}

func TestDesktopInstallRefuseTypography(t *testing.T) {
	if PlanDesktopInstallRefAdmit("") != DesktopNeedsReviewedCommitError() {
		t.Fatal("empty ref")
	}
	if PlanDesktopInstallRefAdmit("deadbeef") != DesktopNeedsReviewedCommitError() {
		t.Fatal("short ref")
	}
	if PlanDesktopInstallRefAdmit("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa") != "" {
		t.Fatal("good ref")
	}
	if DesktopCatalogCommitMovedError() !=
		"The catalog's reviewed commit changed since the dialog read it; inspect it again." {
		t.Fatal("moved")
	}
	if DesktopNoDesktopHalfError() != "This package ships no desktop plugin to install here." {
		t.Fatal("no half")
	}

	fail := DesktopInstallFailure("TESTONLY-err")
	if fail["ok"] != false || fail["error"] != "TESTONLY-err" {
		t.Fatalf("%#v", fail)
	}
	exists := DesktopPluginAlreadyExistsResult("TESTONLY-desk")
	if exists["ok"] != false || exists["exists"] != true {
		t.Fatalf("%#v", exists)
	}
	if !strings.Contains(exists["error"].(string), "already exists") {
		t.Fatalf("%#v", exists["error"])
	}
	moved := DesktopInstallSourceMovedResult(DesktopCatalogCommitMovedError())
	if moved["source_moved"] != true || moved["ok"] != false {
		t.Fatalf("%#v", moved)
	}
	if !strings.Contains(DesktopCouldNotInstallOSError("TESTONLY-os"), "Could not install the desktop plugin:") {
		t.Fatal("os")
	}

	ok := DesktopInstallOKResult(
		"TESTONLY-desk",
		"/TESTONLY/desktop-plugins/TESTONLY-desk",
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		true,
		nil,
	)
	if ok["ok"] != true || ok["paired_with_agent"] != true || ok["plugin_name"] != "TESTONLY-desk" {
		t.Fatalf("%#v", ok)
	}
	w, _ := ok["warnings"].([]string)
	if w == nil || len(w) != 0 {
		t.Fatalf("warnings: %#v", ok["warnings"])
	}
}

func TestDesktopTreeAdmitAndRemove(t *testing.T) {
	if PlanDesktopTreeAdmit("", 100) != "" {
		t.Fatal("ok tree")
	}
	link := PlanDesktopTreeAdmit("TESTONLY/link.js", 100)
	if link != DesktopTreeContainsLinkError("TESTONLY/link.js") {
		t.Fatalf("%q", link)
	}
	big := PlanDesktopTreeAdmit("", DesktopTreeMaxBytes+1)
	if big != DesktopTreeTooLargeError() || !strings.Contains(big, "64 MB") {
		t.Fatalf("%q", big)
	}
	if DesktopTreeMaxBytes != 64*1024*1024 {
		t.Fatal("const")
	}
	if DesktopPluginsDirName != "desktop-plugins" {
		t.Fatal("dir name")
	}

	if DesktopRemoveLinkedRefuse("TESTONLY-desk") !=
		"'TESTONLY-desk' is linked from somewhere else on this host; remove that link where it lives." {
		t.Fatal("linked")
	}
	if DesktopRemoveNotInstalledError("TESTONLY-desk") !=
		"No desktop plugin named 'TESTONLY-desk' is installed." {
		t.Fatal("missing")
	}
	if !strings.Contains(DesktopRemovePairedHalfRefuse("TESTONLY-desk"), "desktop half of an agent plugin") {
		t.Fatal("paired")
	}
	if !strings.Contains(DesktopCouldNotRemoveOSError("TESTONLY-os"), "Could not remove the desktop plugin:") {
		t.Fatal("remove os")
	}
	ok := DesktopRemoveOKResult("TESTONLY-desk", "/TESTONLY/desktop-plugins/TESTONLY-desk", "")
	if ok["ok"] != true || ok["unpaired_from"] != nil {
		t.Fatalf("%#v", ok)
	}
	unpaired := DesktopRemoveOKResult("TESTONLY-desk", "/TESTONLY/desktop-plugins/TESTONLY-desk", "TESTONLY-agent")
	if unpaired["unpaired_from"] != "TESTONLY-agent" {
		t.Fatalf("%#v", unpaired)
	}
}

func TestAutoUpdateStateAndPlanSet(t *testing.T) {
	st := AutoUpdateStateFixture(true, 12)
	if st["auto_apply"] != true || st["check_hours"] != float64(12) {
		t.Fatalf("%#v", st)
	}
	refuse, err := PlanSetAutoUpdate(true, true, 24)
	if refuse != nil || err != ManagedAutoUpdateRefuse() {
		t.Fatalf("%#v %q", refuse, err)
	}
	ok, err := PlanSetAutoUpdate(false, false, 0)
	if err != "" || ok["auto_apply"] != false || ok["check_hours"] != float64(0) {
		t.Fatalf("%#v %q", ok, err)
	}
	line := PluginsAutoUpdateCLILine(false, 0)
	if !strings.Contains(line, "Plugin auto-update: off") ||
		!strings.Contains(line, "plugins.auto_update_check_hours is 0") {
		t.Fatalf("%q", line)
	}
}
