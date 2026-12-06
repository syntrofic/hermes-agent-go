package plugins

import (
	"strings"
	"testing"
)

func TestPlanCopyExampleFiles(t *testing.T) {
	if ExampleFileRealName("config.yaml.example") != "config.yaml" {
		t.Fatal("stem")
	}
	if !IsExampleFilename("a.example") || IsExampleFilename("a.yaml") {
		t.Fatal("suffix")
	}
	if CopyExampleCreatedLine("config.yaml", "config.yaml.example") != "  Created config.yaml from config.yaml.example" {
		t.Fatal("created")
	}
	if !strings.HasPrefix(CopyExampleFailedWarning("x.example", "TESTONLY-eperm"), "Warning: Failed to copy x.example: ") {
		t.Fatal("warn")
	}
	lines := PlanCopyExampleFiles([]ExampleFileFixture{
		{ExampleName: "config.yaml.example", DestExists: true},
		{ExampleName: "settings.json.example", DestExists: false},
		{ExampleName: "bad.example", DestExists: false, CopyError: "TESTONLY-eperm"},
		{ExampleName: "not-example.yaml", DestExists: false},
	})
	if len(lines) != 3 {
		t.Fatalf("len=%d %#v", len(lines), lines)
	}
	if !lines[0].Skipped || lines[0].Line != "" {
		t.Fatalf("skip: %+v", lines[0])
	}
	if lines[1].Line != "  Created settings.json from settings.json.example" {
		t.Fatalf("create: %+v", lines[1])
	}
	if lines[2].Line != "Warning: Failed to copy bad.example: TESTONLY-eperm" {
		t.Fatalf("fail: %+v", lines[2])
	}
}

func TestPlanDisplayAfterInstall(t *testing.T) {
	skip := PlanDisplayAfterInstall("TESTONLY/id", "/TESTONLY/plugins/p", true, false)
	if skip.Outcome != AfterInstallBriefSkip {
		t.Fatalf("brief skip: %+v", skip)
	}
	show := PlanDisplayAfterInstall("TESTONLY/id", "/TESTONLY/plugins/p", true, true)
	if show.Outcome != AfterInstallShowFile || show.Body != "" {
		t.Fatalf("show file: %+v", show)
	}
	def := PlanDisplayAfterInstall("owner/TESTONLY-repo", "/TESTONLY/plugins/TESTONLY-p", false, false)
	if def.Outcome != AfterInstallDefaultPanel || def.Title != AfterInstallDefaultTitle {
		t.Fatalf("default: %+v", def)
	}
	if def.Body != "Plugin installed: owner/TESTONLY-repo\nLocation: /TESTONLY/plugins/TESTONLY-p" {
		t.Fatalf("body: %q", def.Body)
	}
	if DashboardAfterInstallPath(false, "/TESTONLY/x") != "" {
		t.Fatal("null path")
	}
	if DashboardAfterInstallPath(true, "/TESTONLY/plugins/p/after-install.md") != "/TESTONLY/plugins/p/after-install.md" {
		t.Fatal("path")
	}
	if AfterInstallFileName != "after-install.md" {
		t.Fatal("filename")
	}
}

func TestRefuseProviderPluginsFolder(t *testing.T) {
	if !IsProviderPluginsFolderName("Model-Providers") || IsProviderPluginsFolderName("other") {
		t.Fatal("casefold")
	}
	err := RefuseProviderPluginsFolderError("model-providers")
	if !strings.Contains(err, "reserves for provider plugins") || !strings.Contains(err, "model-providers") {
		t.Fatalf("%q", err)
	}
	if PlanRefuseProviderPluginsFolder("web", false, false) != "" {
		t.Fatal("unrelated")
	}
	if PlanRefuseProviderPluginsFolder("model-providers", true, true) != "" {
		t.Fatal("re-clone allowed")
	}
	if PlanRefuseProviderPluginsFolder("MODEL-PROVIDERS", false, false) == "" {
		t.Fatal("must refuse")
	}
}

func TestPluginOutsideLinkAndSanitizeErrorLines(t *testing.T) {
	msg := PluginOutsideLinkError("TESTONLY-link", "/TESTONLY/outside/checkout")
	if !strings.Contains(msg, "is a link to /TESTONLY/outside/checkout") {
		t.Fatalf("%q", msg)
	}
	if !strings.Contains(msg, "outside the plugins directory") || !strings.Contains(msg, "does not change files there") {
		t.Fatalf("%q", msg)
	}
	esc := PluginOutsideLinkError("a<b>", "c&d")
	if !strings.Contains(esc, "a&lt;b&gt;") || !strings.Contains(esc, "c&amp;d") {
		t.Fatalf("escape: %q", esc)
	}
	_, err := SanitizePluginName("..", "/TESTONLY/plugins", true)
	if err == nil {
		t.Fatal("expected sanitize err")
	}
	line := SanitizePluginNameErrorLine(err)
	if !strings.HasPrefix(line, "Error: Invalid plugin name") {
		t.Fatalf("line: %q", line)
	}
	// Escape typography must not echo resolved paths — only the name.
	if strings.Contains(err.Error(), "/TESTONLY/plugins") {
		t.Fatalf("must not echo pluginsDir: %q", err.Error())
	}
	_, err = SanitizePluginName("a/../../etc", "/TESTONLY/plugins", true)
	if err == nil || !strings.Contains(err.Error(), "must not contain '..'") {
		t.Fatalf("dotdot: %v", err)
	}
	// Name may contain "../" segments; the error must not append a resolved absolute path.
	if strings.Contains(err.Error(), "/TESTONLY/plugins") {
		t.Fatalf("must not echo pluginsDir: %q", err.Error())
	}
	_, err = SanitizePluginName("web/firecrawl", "/TESTONLY/plugins", false)
	if err == nil || !strings.Contains(err.Error(), "must not contain '/'") {
		t.Fatalf("slash: %v", err)
	}
}
