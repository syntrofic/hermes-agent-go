package plugins

import (
	"strings"
	"testing"
)

func TestDashboardScopedAndAuxInheritTypography(t *testing.T) {
	if !ShouldIgnoreDashboardAuthWrongScope("profile:a", "launch") ||
		ShouldIgnoreDashboardAuthWrongScope("launch", "launch") {
		t.Fatal("scope gate")
	}
	w := DashboardAuthWrongScopeWarning("TESTONLY-plug", "auth", "profile:a", "launch")
	if !strings.Contains(w, "from profile scope profile:a") ||
		!strings.Contains(w, "owned by launch scope launch") ||
		!strings.Contains(w, "dashboard-auth provider 'auth'") {
		t.Fatalf("%q", w)
	}
	if RegisteredDashboardAuthInfo("TESTONLY-plug", "auth", "Auth") !=
		"Plugin 'TESTONLY-plug' registered dashboard-auth provider: auth (Auth)" {
		t.Fatal("info")
	}
	if RegisteredMemoryProviderDebug("TESTONLY-plug", "mem") !=
		"Plugin 'TESTONLY-plug' registered memory provider: mem" {
		t.Fatal("mem")
	}
	if RegisteredContextReferenceInfo("TESTONLY-plug", "doc") !=
		"Plugin 'TESTONLY-plug' registered context reference: @doc:" {
		t.Fatal("ctx")
	}
	rej := ScopedProviderRejectWarning("Plugin '%s' login backend rejected: %s", "TESTONLY-plug", "not verified")
	if rej != "Plugin 'TESTONLY-plug' login backend rejected: not verified" {
		t.Fatalf("%q", rej)
	}
	if NormalizeScopedProviderName("  Foo ", "strip") != "Foo" ||
		NormalizeScopedProviderName("  Foo ", "lower") != "foo" ||
		NormalizeScopedProviderName("  Foo ", "") != "  Foo " {
		t.Fatal("normalize")
	}
	adm := PlanScopedProviderAdmit("TESTONLY-plug", "a", "memory provider", "MemoryProvider", false, "", "")
	if adm.OK || !strings.Contains(adm.WrongType, "does not inherit") {
		t.Fatalf("%+v", adm)
	}
	adm = PlanScopedProviderAdmit("TESTONLY-plug", "a", "login backend", "LoginBackend", true,
		"Plugin '%s' login backend rejected: %s", "catalog tier too low")
	if adm.OK || adm.RejectWarning != "Plugin 'TESTONLY-plug' login backend rejected: catalog tier too low" {
		t.Fatalf("%+v", adm)
	}
	adm = PlanScopedProviderAdmit("TESTONLY-plug", "a", "web provider", "WebSearchProvider", true, "", "")
	if !adm.OK {
		t.Fatal("ok")
	}
	inh := AuxInheritFromIgnoredWarning("TESTONLY-plug", "my_task", "missing")
	want := "Plugin 'TESTONLY-plug' auxiliary task 'my_task': ignoring inherit_from='missing' — not an inheritable " +
		"built-in auxiliary task or one already registered by a plugin"
	if inh != want {
		t.Fatalf("%q", inh)
	}
}

func TestAdmitRedactionPatterns(t *testing.T) {
	if ExtractRedactionLiteralPrefix("ab[0-9]+") != "ab" || ExtractRedactionLiteralPrefix("xyz") != "xyz" {
		t.Fatal("prefix")
	}
	top, nested := RedactionPatternStructure("ab|.*")
	if !top || nested {
		t.Fatal("top alt")
	}
	top, nested = RedactionPatternStructure("(a+)+")
	if top || !nested {
		t.Fatal("nested")
	}
	top, nested = RedactionPatternStructure("ab(?:x|y)+")
	if top || nested {
		t.Fatal("grouped ok")
	}

	src := PluginRedactionSource("TESTONLY-plug")
	if src != "plugin:TESTONLY-plug" {
		t.Fatal(src)
	}
	n, warns, debug := AdmitRedactionPatterns([]any{nil, "  ", 1}, src, nil)
	if n != 0 || len(warns) != 3 {
		t.Fatalf("%d %v", n, warns)
	}
	if warns[0] != RedactionPatternSkipEmptyWarning(src) {
		t.Fatal("empty")
	}
	n, warns, _ = AdmitRedactionPatterns([]any{"[unterminated"}, src, nil)
	if n != 0 || len(warns) != 1 || !strings.Contains(warns[0], "invalid redaction pattern") {
		t.Fatalf("%v", warns)
	}
	n, warns, _ = AdmitRedactionPatterns([]any{"ab|cd"}, src, nil)
	if n != 0 || len(warns) != 1 || !strings.Contains(warns[0], "top-level alternation") {
		t.Fatalf("%v", warns)
	}
	n, warns, _ = AdmitRedactionPatterns([]any{"(a+)+"}, src, nil)
	if n != 0 || !strings.Contains(warns[0], "nested unbounded") {
		t.Fatalf("%v", warns)
	}
	n, warns, _ = AdmitRedactionPatterns([]any{"a[0-9]+"}, src, nil)
	if n != 0 || !strings.Contains(warns[0], "at least 2 literal") {
		t.Fatalf("%v", warns)
	}
	n, warns, debug = AdmitRedactionPatterns([]any{"tok_[0-9]+", "tok_[0-9]+"}, src, nil)
	if n != 1 || len(warns) != 0 || len(debug) != 1 ||
		!strings.Contains(debug[0], "already registered") {
		t.Fatalf("%d %v %v", n, warns, debug)
	}
	known := map[string]struct{}{"tok_[0-9]+": {}}
	n, _, debug = AdmitRedactionPatterns([]any{"tok_[0-9]+", "zz_[A-Z]+"}, src, known)
	if n != 1 || len(debug) != 1 {
		t.Fatalf("%d %v", n, debug)
	}
	if RedactionPatternsRegisteredInfo(src, 2) != "plugin:TESTONLY-plug: registered 2 redaction pattern(s)" {
		t.Fatal("info")
	}
}
