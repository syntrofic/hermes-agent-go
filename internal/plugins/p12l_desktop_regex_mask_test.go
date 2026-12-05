package plugins_test

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestValidateDesktopRegexLiteralMasked(t *testing.T) {
	dir := writeDesktopPlugin(t, "testonly-desk-re",
		"const re = /<script[\\s\\S]*?<\\/script>/gi;\nexport function ok(){}\n", false)
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := desktopCheck(rep)
	if !found || !ok {
		t.Fatalf("regex literal sanitizer must pass: %q %s", detail, plugins.FormatValidate(rep))
	}
}

func TestValidateDesktopScriptStringStillFails(t *testing.T) {
	dir := writeDesktopPlugin(t, "testonly-desk-str",
		"el.innerHTML = \"<script src=x></script>\"\n", false)
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := desktopCheck(rep)
	if !found || ok || !strings.Contains(detail, "script injection") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidateDesktopNewRegExpReplaceMasked(t *testing.T) {
	dir := writeDesktopPlugin(t, "testonly-desk-repreplace",
		"html.replace(new RegExp(\"<script[^>]*>\", \"gi\"), \"\")\n", false)
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := desktopCheck(rep)
	if !found || !ok {
		t.Fatalf("matcher new RegExp must be masked: %q", detail)
	}
}

func TestValidateDesktopNewRegExpSourceStillFails(t *testing.T) {
	dir := writeDesktopPlugin(t, "testonly-desk-resource",
		"el.innerHTML = new RegExp(\"<script src=x></script>\").source\n", false)
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := desktopCheck(rep)
	if !found || ok || !strings.Contains(detail, "script injection") {
		t.Fatalf("builder RegExp must still fail: %v %q", found, detail)
	}
}

func TestValidateDesktopNewRegExpTestMasked(t *testing.T) {
	dir := writeDesktopPlugin(t, "testonly-desk-retest",
		"if (new RegExp(\"<script>\").test(html)) { return }\n", false)
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := desktopCheck(rep)
	if !found || !ok {
		t.Fatalf(".test matcher must be masked: %q", detail)
	}
}

func TestValidateDesktopEvalUnaffectedByMask(t *testing.T) {
	dir := writeDesktopPlugin(t, "testonly-desk-evalmask",
		"const re = /<script>/;\neval(\"x\")\n", true)
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := desktopCheck(rep)
	if !found || ok || !strings.Contains(detail, "dynamic code evaluation") {
		t.Fatalf("eval must still fail on unmasked haystack: %v %q", found, detail)
	}
}

func TestValidateDesktopCreateElementScriptUnaffected(t *testing.T) {
	dir := writeDesktopPlugin(t, "testonly-desk-cescript",
		"document.createElement('script')\n", false)
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := desktopCheck(rep)
	if !found || ok || !strings.Contains(detail, "script injection") {
		t.Fatalf("%v %q", found, detail)
	}
}
