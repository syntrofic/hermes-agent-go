package plugins

import (
	"strings"
	"testing"
)

func TestScanBlockedResultShape(t *testing.T) {
	res := ScanBlockedResult("TESTONLY-blocked", "caution", []ScanFindingFixture{{
		PatternID:   "TESTONLY-pattern-1",
		Severity:    "high",
		Category:    "TESTONLY-cat",
		File:        "TESTONLY-file.py",
		Line:        3,
		Description: "TESTONLY-desc",
	}})
	if res["ok"] != false || res["scan_blocked"] != true {
		t.Fatalf("flags: %#v", res)
	}
	if res["scan_verdict"] != "caution" || res["error"] != "TESTONLY-blocked" {
		t.Fatalf("verdict/error: %#v", res)
	}
	findings, _ := res["scan_findings"].([]map[string]any)
	if len(findings) != 1 {
		t.Fatalf("findings len=%d", len(findings))
	}
	// Assert pattern_id only for threat identity (do not echo description in reports).
	if findings[0]["pattern_id"] != "TESTONLY-pattern-1" {
		t.Fatalf("pattern_id: %#v", findings[0]["pattern_id"])
	}
	if findings[0]["file"] != "TESTONLY-file.py" || findings[0]["line"] != 3 {
		t.Fatalf("loc: %#v", findings[0])
	}
	def := ScanBlockedResult("TESTONLY-x", "", nil)
	if def["scan_verdict"] != "dangerous" {
		t.Fatalf("default verdict: %#v", def["scan_verdict"])
	}
	findings2, _ := def["scan_findings"].([]map[string]any)
	if findings2 == nil || len(findings2) != 0 {
		t.Fatalf("empty findings: %#v", findings2)
	}
}

func TestConsentRequiredResult(t *testing.T) {
	res := ConsentRequiredResult("TESTONLY-widen", "TESTONLY-p", "abcdef01", map[string][]string{
		"tools": {"TESTONLY-tool"},
	})
	if res["ok"] != false || res["consent_required"] != true {
		t.Fatalf("%#v", res)
	}
	if res["name"] != "TESTONLY-p" || res["sha"] != "abcdef01" {
		t.Fatalf("ids: %#v", res)
	}
}

func TestMapUnattendedApplyResult(t *testing.T) {
	exc := MapUnattendedApplyResult("TESTONLY-a", nil, "TimeoutError", "boom")
	if exc.Status != "failed" || exc.Detail != "TimeoutError: boom" {
		t.Fatalf("exc: %+v", exc)
	}
	held := MapUnattendedApplyResult("TESTONLY-a", map[string]any{
		"held": true, "error": HeldWithRefReason("TESTONLY-a"),
	}, "", "")
	if held.Status != "held" || !strings.Contains(held.Detail, "held with --ref") {
		t.Fatalf("held: %+v", held)
	}
	consent := MapUnattendedApplyResult("TESTONLY-a", ConsentRequiredResult("widen", "TESTONLY-a", "sha", nil), "", "")
	if consent.Status != "needs_review" || consent.Detail != "widen" {
		t.Fatalf("consent: %+v", consent)
	}
	blocked := MapUnattendedApplyResult("TESTONLY-a", ScanBlockedResult("TESTONLY-blocked", "caution", nil), "", "")
	if blocked.Status != "needs_review" || blocked.Detail != "TESTONLY-blocked" {
		t.Fatalf("blocked: %+v", blocked)
	}
	fail := MapUnattendedApplyResult("TESTONLY-a", map[string]any{"ok": false, "error": "TESTONLY-err"}, "", "")
	if fail.Status != "failed" || fail.Detail != "TESTONLY-err" {
		t.Fatalf("fail: %+v", fail)
	}
	updated := MapUnattendedApplyResult("TESTONLY-a", map[string]any{"ok": true, "name": "TESTONLY-renamed"}, "", "")
	if updated.Status != "updated" || updated.Name != "TESTONLY-renamed" || updated.Detail != "" {
		t.Fatalf("updated: %+v", updated)
	}
	current := MapUnattendedApplyResult("TESTONLY-a", map[string]any{"ok": true, "unchanged": true}, "", "")
	if current.Status != "current" || current.Name != "TESTONLY-a" {
		t.Fatalf("current: %+v", current)
	}
}

func TestUnattendedApplyTypographyExtras(t *testing.T) {
	if !strings.Contains(PluginNoLongerInstalledError("TESTONLY-x"), "is no longer installed.") {
		t.Fatal("missing")
	}
	if !strings.Contains(ManagedAutoUpdateRefuse(), "managed by a package manager") {
		t.Fatal("managed")
	}
	if !IsGatewayTransformHook("pre_command") || IsGatewayTransformHook("on_tool_call") {
		t.Fatal("transform set")
	}
	if ActivationKeyLeaf("user/TESTONLY-plug") != "TESTONLY-plug" {
		t.Fatal("leaf")
	}
}

func TestBuildPluginActivationSummaryAndFind(t *testing.T) {
	sum := BuildPluginActivationSummary(ActivationSummaryInput{
		PluginKey:    "user/TESTONLY-plug",
		ManifestName: "TESTONLY-plug",
		Regs: []OwnershipRegFixture{
			{Kind: "command", Key: "cmd_b", Active: true},
			{Kind: "command", Key: "cmd_a", Active: true},
			{Kind: "command", Key: "dead", Active: false},
			{Kind: "hook", Key: "pre_command", Active: true},
			{Kind: "hook", Key: "on_session_start", Active: true},
			{Kind: "slack_action_handler", Key: "btn1", Active: true},
			{Kind: "locale", Key: "en.cli", Active: true},
			{Kind: "tool", Key: "tool_from_ledger", Active: true},
			{Kind: "system_prompt_section", Key: "sec1", Active: true},
			{Kind: "portable_mcp", Key: "mcp_a", Active: true},
		},
		ToolsRegistered:   []string{"tool_reg"},
		ProvidesTools:     []string{"tool_manifest"},
		PlatformCallbacks: []string{"telegram"},
		PortableMCPOwned:  []string{"mcp_b"},
		MissingDeps:       []string{"TESTONLY-dep"},
	})
	if sum["name"] != "TESTONLY-plug" || sum["key"] != "user/TESTONLY-plug" {
		t.Fatalf("ids: %#v", sum)
	}
	now, _ := sum["activated_now"].(map[string]any)
	cmds, _ := now["gateway_commands"].([]string)
	if len(cmds) != 2 || cmds[0] != "cmd_a" || cmds[1] != "cmd_b" {
		t.Fatalf("commands: %#v", cmds)
	}
	tr, _ := now["gateway_transforms"].([]string)
	if len(tr) != 1 || tr[0] != "pre_command" {
		t.Fatalf("transforms: %#v", tr)
	}
	hooks, _ := now["hooks"].([]string)
	if len(hooks) != 1 || hooks[0] != "on_session_start" {
		t.Fatalf("hooks: %#v", hooks)
	}
	cbs, _ := now["callbacks"].([]string)
	if len(cbs) != 2 || cbs[0] != "slack:btn1" || cbs[1] != "telegram" {
		// sorted: slack:btn1, telegram
		if !(len(cbs) == 2 && ((cbs[0] == "slack:btn1" && cbs[1] == "telegram") || (cbs[0] == "telegram" && cbs[1] == "slack:btn1"))) {
			t.Fatalf("callbacks: %#v", cbs)
		}
	}
	def, _ := sum["deferred"].(map[string]any)
	tools, _ := def["tools"].([]string)
	if len(tools) != 3 {
		t.Fatalf("tools: %#v", tools)
	}
	mcps, _ := def["mcp_servers"].([]string)
	if len(mcps) != 2 {
		t.Fatalf("mcp: %#v", mcps)
	}
	missing, _ := sum["missing_dependencies"].([]string)
	if len(missing) != 1 || missing[0] != "TESTONLY-dep" {
		t.Fatalf("missing: %#v", missing)
	}

	prov := BuildPluginActivationSummary(ActivationSummaryInput{
		PluginKey: "TESTONLY-prov", ManifestName: "TESTONLY-prov", ManifestKind: "model-provider",
	})
	now2, _ := prov["activated_now"].(map[string]any)
	if p, _ := now2["provider"].([]string); len(p) != 1 || p[0] != "TESTONLY-prov" {
		t.Fatalf("provider: %#v", now2["provider"])
	}
	provErr := BuildPluginActivationSummary(ActivationSummaryInput{
		PluginKey: "TESTONLY-prov", ManifestKind: "model-provider", LoadError: "TESTONLY-import",
	})
	if provErr["load_error"] != "TESTONLY-import" {
		t.Fatalf("load_error: %#v", provErr["load_error"])
	}
	now3, _ := provErr["activated_now"].(map[string]any)
	if _, has := now3["provider"]; has {
		t.Fatal("provider must be absent when load_error set")
	}

	blocked := DependencyBlockedSummary("TESTONLY-b", "user/TESTONLY-b", []string{"TESTONLY-dep"})
	if len(blocked["missing_dependencies"].([]string)) != 1 {
		t.Fatal("blocked")
	}

	found := FindActivation([]map[string]any{sum, blocked}, "TESTONLY-plug")
	if found == nil || found["key"] != "user/TESTONLY-plug" {
		t.Fatalf("find by name: %#v", found)
	}
	found = FindActivation([]map[string]any{sum}, "user/TESTONLY-plug")
	if found == nil {
		t.Fatal("find by key")
	}
	found = FindActivation([]map[string]any{sum}, "TESTONLY-plug")
	if found == nil {
		t.Fatal("find by leaf")
	}
	if FindActivation([]map[string]any{sum}, "TESTONLY-missing") != nil {
		t.Fatal("miss")
	}
}

func TestNeedsReviewFeedsUnattendedSummary(t *testing.T) {
	row := MapUnattendedApplyResult("TESTONLY-a", ScanBlockedResult("TESTONLY-blocked", "caution", []ScanFindingFixture{
		{PatternID: "TESTONLY-pattern-2"},
	}), "", "")
	lines := UnattendedSummaryLines(UnattendedOutcome{
		Results: []UnattendedResult{{Status: row.Status, Name: row.Name, Detail: row.Detail}},
	})
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "! needs review") || !strings.Contains(joined, "TESTONLY-a") {
		t.Fatalf("summary: %q", joined)
	}
	if !strings.Contains(joined, "Review those with `hermes plugins update <name>`") {
		t.Fatalf("review footer: %q", joined)
	}
}
