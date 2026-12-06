package plugins

import (
	"strings"
	"testing"
)

func TestPlanPluginsUpdateFlags(t *testing.T) {
	if PlanPluginsUpdateFlags("x", false, false) != "" {
		t.Fatal("plain named update should admit")
	}
	if PlanPluginsUpdateFlags("", false, false) != "" {
		t.Fatal("update-all should admit")
	}
	yes := PlanPluginsUpdateFlags("x", true, false)
	if !strings.Contains(yes, "--yes only applies") {
		t.Fatalf("yes+name: %q", yes)
	}
	force := PlanPluginsUpdateFlags("", false, true)
	if !strings.Contains(force, "--force applies to one named") {
		t.Fatalf("force+all: %q", force)
	}
	if PlanPluginsUpdateFlags("x", false, true) != "" {
		t.Fatal("named+force should admit")
	}
}

func TestPluginsUpdatePinnedAndNotGitRefuse(t *testing.T) {
	pinned := PluginsUpdatePinnedRefuse("TESTONLY-p", "abc123", "https://example.invalid/TESTONLY-repo.git")
	if !strings.Contains(pinned, "is pinned to abc123") {
		t.Fatalf("pinned: %q", pinned)
	}
	if !strings.Contains(pinned, "`hermes plugins install https://example.invalid/TESTONLY-repo.git --force --ref <40-character commit SHA>`") {
		t.Fatalf("install hint: %q", pinned)
	}
	esc := PluginsUpdatePinnedRefuse("TESTONLY-p", "r1", "a<b>&c")
	if !strings.Contains(esc, "a&lt;b&gt;&amp;c") {
		t.Fatalf("escape: %q", esc)
	}
	notGit := PluginsUpdateNotGitRefuse("TESTONLY-p")
	if !strings.Contains(notGit, "was not installed from git") || !strings.Contains(notGit, "Cannot update.") {
		t.Fatalf("not git: %q", notGit)
	}
}

func TestPluginsAdoptRefuseAndSuccessTypography(t *testing.T) {
	if !strings.Contains(PluginsAdoptNotClassifiableError("TESTONLY-a"), "not classifiable.") {
		t.Fatal("classifiable")
	}
	ns := PluginsAdoptNotSelfClonedError("TESTONLY-a", "bundled")
	if !strings.Contains(ns, "is bundled, not self-cloned") {
		t.Fatalf("klass: %q", ns)
	}
	no := PluginsAdoptNoOriginError("TESTONLY-a")
	if !strings.Contains(no, "no readable git origin remote") {
		t.Fatalf("origin: %q", no)
	}
	inst := PluginsAdoptOriginNotInstallableError("TESTONLY-bad")
	if !strings.Contains(inst, "not installable: TESTONLY-bad") {
		t.Fatalf("installable: %q", inst)
	}
	dup := PluginsAdoptAlreadyHasProvenanceError("TESTONLY-a")
	if !strings.Contains(dup, "already has a provenance row.") {
		t.Fatalf("dup: %q", dup)
	}
	ok := PluginsAdoptSuccessLine("TESTONLY-a", "https://example.invalid/TESTONLY.git", "0123456789abcdef")
	if !strings.Contains(ok, "✓ Adopted TESTONLY-a") {
		t.Fatalf("success: %q", ok)
	}
	if !strings.Contains(ok, "revision: 0123456789ab") || strings.Contains(ok, "0123456789abcdef") {
		t.Fatalf("trunc: %q", ok)
	}
	unk := PluginsAdoptSuccessLine("TESTONLY-a", "s", "")
	if !strings.Contains(unk, "revision: unknown") {
		t.Fatalf("unknown rev: %q", unk)
	}
}

func TestPluginStateQuotaExceededTypography(t *testing.T) {
	if WouldExceedPluginStateQuota(PluginStateQuotaBytes) {
		t.Fatal("exact quota must not exceed")
	}
	if !WouldExceedPluginStateQuota(PluginStateQuotaBytes + 1) {
		t.Fatal("quota+1 must exceed")
	}
	msg := PluginStateQuotaExceededError(PluginStateQuotaBytes + 1)
	if !strings.Contains(msg, "Plugin state quota exceeded:") {
		t.Fatalf("msg: %q", msg)
	}
	if !strings.Contains(msg, "per-plugin quota") {
		t.Fatalf("quota phrase: %q", msg)
	}
}
