package plugins

import (
	"strings"
	"testing"
)

func TestPlanClearPluginBytecode(t *testing.T) {
	if !IsPluginBytecodeCacheName("__pycache__") || IsPluginBytecodeCacheName("cache") {
		t.Fatal("name")
	}
	n := PlanClearPluginBytecode([]BytecodeCacheFixture{
		{RelPath: "pkg/__pycache__", IsDir: true, RemovedSuccessfully: true},
		{RelPath: "a/__pycache__", IsDir: true, RemovedSuccessfully: false}, // rmtree failed / still exists
		{RelPath: "file.py", IsDir: false, RemovedSuccessfully: true},
		{RelPath: "other/cache", IsDir: true, RemovedSuccessfully: true},
	}, false)
	if n != 1 {
		t.Fatalf("removed=%d", n)
	}
	if PlanClearPluginBytecode([]BytecodeCacheFixture{
		{RelPath: "x/__pycache__", IsDir: true, RemovedSuccessfully: true},
	}, true) != 0 {
		t.Fatal("walk error")
	}
	got := FilterBytecodeCachePaths([]string{
		"a/__pycache__", "b/mod.py", "c/__pycache__",
	})
	if len(got) != 2 || got[0] != "a/__pycache__" || got[1] != "c/__pycache__" {
		t.Fatalf("%v", got)
	}
}

func TestResolveCloneTimeoutWarnings(t *testing.T) {
	if !strings.Contains(CloneTimeoutInvalidWarning(), "must be a positive integer") {
		t.Fatal("invalid warn")
	}
	if !strings.Contains(CloneTimeoutInvalidWarning(), "using 300s") {
		t.Fatal("default in warn")
	}
	if !strings.Contains(CloneTimeoutClampWarning(), "exceeds 3600s") {
		t.Fatal("clamp warn")
	}
	if CloneTimeoutHint != "On a slow connection, raise plugins.clone_timeout_seconds in config.yaml." {
		t.Fatal("hint")
	}
	ok := ResolveCloneTimeoutSeconds(120, false)
	if ok.Seconds != 120 || ok.Warning != "" {
		t.Fatalf("%+v", ok)
	}
	bad := ResolveCloneTimeoutSeconds(0, false)
	if bad.Seconds != DefaultCloneTimeoutSeconds || bad.Warning != CloneTimeoutInvalidWarning() {
		t.Fatalf("%+v", bad)
	}
	boolBad := ResolveCloneTimeoutSeconds(1, true)
	if boolBad.Seconds != DefaultCloneTimeoutSeconds || boolBad.Warning == "" {
		t.Fatalf("bool: %+v", boolBad)
	}
	clamp := ResolveCloneTimeoutSeconds(99999, false)
	if clamp.Seconds != MaxCloneTimeoutSeconds || clamp.Warning != CloneTimeoutClampWarning() {
		t.Fatalf("%+v", clamp)
	}
	// ClampCloneTimeoutSeconds stays silent (existing helper)
	if ClampCloneTimeoutSeconds(99999) != MaxCloneTimeoutSeconds {
		t.Fatal("clamp helper")
	}
	fromNil := ResolveCloneTimeoutFromAny(nil)
	if fromNil.Seconds != DefaultCloneTimeoutSeconds || fromNil.Warning == "" {
		t.Fatalf("nil: %+v", fromNil)
	}
	fromBool := ResolveCloneTimeoutFromAny(true)
	if fromBool.Warning == "" {
		t.Fatal("bool any")
	}
	fromFloat := ResolveCloneTimeoutFromAny(float64(300))
	if fromFloat.Seconds != DefaultCloneTimeoutSeconds {
		t.Fatalf("float rejected: %+v", fromFloat)
	}
	fromInt := ResolveCloneTimeoutFromAny(45)
	if fromInt.Seconds != 45 || fromInt.Warning != "" {
		t.Fatalf("int: %+v", fromInt)
	}
}

func TestMissingEnvPromptTypography(t *testing.T) {
	if MissingEnvPromptHeader("") != "this plugin requires the following environment variables:" {
		t.Fatal("default name")
	}
	if MissingEnvPromptHeader("TESTONLY-p") != "TESTONLY-p requires the following environment variables:" {
		t.Fatal("named")
	}
	if MissingEnvSpecLine("TESTONLY_KEY", "desc") != "  TESTONLY_KEY — desc" {
		t.Fatal("spec desc")
	}
	if MissingEnvSpecLine("TESTONLY_KEY", "") != "  TESTONLY_KEY" {
		t.Fatal("spec bare")
	}
	if !strings.Contains(MissingEnvURLHint("https://example.invalid/TESTONLY"), "Get yours at:") {
		t.Fatal("url")
	}
	if MissingEnvPromptLabel("TESTONLY_KEY") != "  TESTONLY_KEY: " {
		t.Fatal("label")
	}
	home := "~/.hermes"
	if MissingEnvInterruptSkip(home) != "  Skipped (you can set these later in ~/.hermes/.env)" {
		t.Fatal("interrupt")
	}
	if MissingEnvEmptySkip("TESTONLY_KEY", home) != "  Skipped (set TESTONLY_KEY in ~/.hermes/.env later)" {
		t.Fatal("empty")
	}
	if MissingEnvSavedLine(home) != "✓ Saved to ~/.hermes/.env" {
		t.Fatal("saved")
	}
	kind, line := PlanMissingEnvPromptStep("TESTONLY_KEY", home, true, false)
	if kind != MissingEnvStepInterrupt || line != MissingEnvInterruptSkip(home) {
		t.Fatalf("interrupt step: %s %q", kind, line)
	}
	kind, line = PlanMissingEnvPromptStep("TESTONLY_KEY", home, false, false)
	if kind != MissingEnvStepEmpty || line != MissingEnvEmptySkip("TESTONLY_KEY", home) {
		t.Fatalf("empty step: %s %q", kind, line)
	}
	kind, line = PlanMissingEnvPromptStep("TESTONLY_KEY", home, false, true)
	if kind != MissingEnvStepWouldSave || line != MissingEnvSavedLine(home) {
		t.Fatalf("save step: %s %q", kind, line)
	}
	// would_save must not imply a write happened — line only.
	man := map[string]any{"requires_env": []any{"TESTONLY_A", map[string]any{"name": "TESTONLY_B"}}}
	names := MissingEnvNames(man, map[string]string{"TESTONLY_A": "set"})
	if len(names) != 1 || names[0] != "TESTONLY_B" {
		t.Fatalf("names: %v", names)
	}
}

func TestCloneFailureMessageTypography(t *testing.T) {
	msg := CloneFailureMessage("https://example.invalid/TESTONLY/repo.git", "TESTONLY git stderr")
	if !strings.Contains(msg, "Could not download the plugin from https://example.invalid/TESTONLY/repo.git") {
		t.Fatalf("msg: %q", msg)
	}
	if !strings.Contains(msg, "hermes plugins search") || !strings.Contains(msg, "Details: TESTONLY git stderr") {
		t.Fatalf("details: %q", msg)
	}
	// Official names the GITHUB_TOKEN env key; assert key name only, never a value.
	if !strings.Contains(msg, "GITHUB_TOKEN") {
		t.Fatal("token key mention")
	}
}
