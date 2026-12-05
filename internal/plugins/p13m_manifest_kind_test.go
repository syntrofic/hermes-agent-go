package plugins

import (
	"strings"
	"testing"
)

func TestDetectKindFromSourceParity(t *testing.T) {
	if DetectKindFromSource("def register_memory_provider():\n pass") != "exclusive" {
		t.Fatal("memory")
	}
	if DetectKindFromSource("class CronScheduler: pass") != "exclusive" {
		t.Fatal("cron")
	}
	if DetectKindFromSource("register_computer_use_provider") != "exclusive" {
		t.Fatal("computer-use")
	}
	src := "def register_provider(p):\n  return ProviderProfile()\n"
	if DetectKindFromSource(src) != "model-provider" {
		t.Fatal("model-provider")
	}
	if DetectKindFromSource("def register_provider(): pass") != "" {
		t.Fatal("register_provider alone")
	}
	if DetectKindFromSource("print('hi')") != "" {
		t.Fatal("plain")
	}
}

func TestManifestKindNormalizeAndDetect(t *testing.T) {
	if ManifestKind(map[string]any{"kind": "platform"}, "") != "platform" {
		t.Fatal("platform")
	}
	if ManifestKind(map[string]any{"kind": "Nope"}, "") != "standalone" {
		t.Fatal("unknown")
	}
	if ManifestKind(map[string]any{"kind": "standalone"}, "MemoryProvider") != "standalone" {
		t.Fatal("explicit standalone must not auto-detect")
	}
	if ManifestKind(map[string]any{}, "MemoryProvider x") != "exclusive" {
		t.Fatal("undeclared + marker")
	}
	if ManifestKind(map[string]any{}, "") != "standalone" {
		t.Fatal("default")
	}
}

func TestUnknownPluginKindWarningTypography(t *testing.T) {
	got := UnknownPluginKindWarning("weird")
	if !strings.Contains(got, "unknown kind 'weird'") {
		t.Fatalf("%q", got)
	}
	if !strings.Contains(got, "backend") || !strings.Contains(got, "model-provider") {
		t.Fatalf("valid list: %q", got)
	}
	if !strings.HasSuffix(got, "treating as 'standalone'") {
		t.Fatalf("%q", got)
	}
	if UnknownPluginKindWarning("backend") != "" {
		t.Fatal("known")
	}
	if UnknownPluginKindWarning(nil) != "" || UnknownPluginKindWarning(1) != "" {
		t.Fatal("non-string")
	}
}

func TestRequiresHermesErrorTypography(t *testing.T) {
	if RequiresHermesError("", "0.23.6") != "" {
		t.Fatal("empty")
	}
	if RequiresHermesError(">=0.23.6", "0.23.6") != "" {
		t.Fatal("satisfied")
	}
	got := RequiresHermesError(">=99.0.0", "0.23.6")
	if got != "requires hermes >=99.0.0, running 0.23.6" {
		t.Fatalf("%q", got)
	}
	if !VersionSatisfies(">=0.23.0", "0.23.6") {
		t.Fatal("VersionSatisfies")
	}
}

func TestEnvNameListAndManifestKey(t *testing.T) {
	if EnvNameList("X") != nil {
		t.Fatal("non-list")
	}
	if len(EnvNameList([]any{"A", "B"})) != 2 {
		t.Fatal("list")
	}
	if ManifestKey("gateway/x", "X") != "gateway/x" {
		t.Fatal("key")
	}
	if ManifestKey("", "X") != "X" {
		t.Fatal("name")
	}
	kinds := ValidPluginKinds()
	if len(kinds) != 5 || kinds[0] != "backend" {
		t.Fatalf("%v", kinds)
	}
}
