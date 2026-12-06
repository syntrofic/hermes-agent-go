package plugins

import (
	"strings"
	"testing"
)

func TestPlanGoLiveAttachAndOutcome(t *testing.T) {
	base := BuildPluginActivationSummary(ActivationSummaryInput{
		PluginKey: "user/TESTONLY-plug", ManifestName: "TESTONLY-plug",
		Regs: []OwnershipRegFixture{
			{Kind: "portable_mcp", Key: "TESTONLY-mcp", Active: true},
			{Kind: "tool", Key: "TESTONLY-tool", Active: true},
			{Kind: "system_prompt_section", Key: "TESTONLY-sec", Active: true},
		},
	})
	def, _ := base["deferred"].(map[string]any)
	if _, has := def["mcp_servers"]; !has {
		t.Fatal("expected deferred mcp before attach")
	}
	attached := PlanGoLiveAttach(base, []MCPServerLiveFixture{
		{Name: "TESTONLY-mcp", Connected: true, Tools: []string{"TESTONLY-t1", "TESTONLY-t2"}},
		{Name: "TESTONLY-bad", Connected: false, Error: "TESTONLY-dial"},
	}, []SkillLiveFixture{{Name: "TESTONLY-skill"}})
	live, _ := attached["live_now"].(map[string]any)
	servers, _ := live["mcp_servers"].([]any)
	if len(servers) != 2 {
		t.Fatalf("servers: %#v", servers)
	}
	skills, _ := live["skills"].([]any)
	if len(skills) != 1 {
		t.Fatalf("skills: %#v", skills)
	}
	def2, _ := attached["deferred"].(map[string]any)
	if _, has := def2["mcp_servers"]; has {
		t.Fatal("mcp_servers must leave deferred after attach")
	}
	if _, has := def2["tools"]; !has {
		t.Fatal("tools stay deferred")
	}
	// original unchanged
	if _, has := base["live_now"]; has {
		t.Fatal("must not mutate input")
	}

	raised := PlanGoLiveOutcome(true, base, nil, false, nil, nil)
	if raised.Activation != nil || !raised.Failed {
		t.Fatalf("raised: %+v", raised)
	}
	ok := PlanGoLiveOutcome(false, base, nil, false, []MCPServerLiveFixture{
		{Name: "TESTONLY-mcp", Connected: true, Tools: []string{"a"}},
	}, nil)
	if ok.Failed || ok.Activation["live_now"] == nil {
		t.Fatalf("ok: %+v", ok)
	}
	blocked := DependencyBlockedSummary("TESTONLY-b", "user/TESTONLY-b", []string{"TESTONLY-dep"})
	miss := PlanGoLiveOutcome(false, nil, blocked, false, nil, nil)
	if miss.Failed || miss.Activation["key"] != "user/TESTONLY-b" {
		t.Fatalf("blocked: %+v", miss)
	}
	fail := PlanGoLiveOutcome(false, nil, nil, true, nil, nil)
	if !fail.Failed || fail.Activation != nil {
		t.Fatalf("failed: %+v", fail)
	}

	notice := LiveNotice(ok.Activation)
	if !strings.Contains(notice, "plugin TESTONLY-plug") || !strings.Contains(notice, "TESTONLY-mcp") {
		t.Fatalf("notice: %q", notice)
	}
}

func TestActivatePluginNowResultAndGaps(t *testing.T) {
	act := map[string]any{"name": "TESTONLY-p", "key": "TESTONLY-p", "activated_now": map[string]any{
		"provider": []string{"TESTONLY-p"},
	}}
	res := ActivatePluginNowResult(true, act, false, "")
	if res["gateway_reloaded"] != true || res["activation"] == nil {
		t.Fatalf("%#v", res)
	}
	withBE := ActivatePluginNowResult(false, act, true, "TESTONLY-backend")
	if withBE["backend_error"] != "TESTONLY-backend" || withBE["restart_required"] != true {
		t.Fatalf("%#v", withBE)
	}
	merged := MergeActivateGaps(nil, map[string]any{"name": "TESTONLY-p", "key": "k"},
		[]string{"TESTONLY-dep"}, []string{"TESTONLY-dep", "TESTONLY-other"})
	missing, _ := merged["missing_dependencies"].([]string)
	if len(missing) != 2 {
		t.Fatalf("missing: %#v", missing)
	}
	missingIn, _ := merged["missing_in"].([]string)
	if len(missingIn) != 2 || missingIn[0] != "gateway" || missingIn[1] != "backend" {
		t.Fatalf("missing_in: %#v", missingIn)
	}
	gw := map[string]any{"load_error": "TESTONLY-import", "activated_now": map[string]any{"provider": []string{"x"}}}
	stripped := ApplyGatewayLoadErrorOntoActivation(act, gw)
	if stripped["load_error"] != "TESTONLY-import" {
		t.Fatalf("load_error: %#v", stripped)
	}
	now, _ := stripped["activated_now"].(map[string]any)
	if _, has := now["provider"]; has {
		t.Fatal("provider stripped")
	}
	hint := ActivationHint(ActivatePluginNowResult(true, stripped, false, ""), true)
	if !strings.Contains(hint, "failed to load (TESTONLY-import)") {
		t.Fatalf("hint: %q", hint)
	}
}

func TestDashboardUpdateResponseShapes(t *testing.T) {
	nf := DashboardUpdateNotFoundResult("TESTONLY-p", "/TESTONLY/plugins")
	if nf["ok"] != false || !strings.Contains(nf["error"].(string), "was not found under /TESTONLY/plugins") {
		t.Fatalf("%#v", nf)
	}
	held := DashboardUpdateHeldResult("TESTONLY-p", HeldWithRefReason("TESTONLY-p"))
	if held["held"] != true || held["name"] != "TESTONLY-p" {
		t.Fatalf("%#v", held)
	}
	pinned := DashboardUpdatePinnedRefuse("TESTONLY-p", "abc123", "https://example.invalid/TESTONLY.git")
	if !strings.Contains(pinned, "is pinned to abc123;") || !strings.Contains(pinned, "to move it.") {
		t.Fatalf("pinned: %q", pinned)
	}
	if DashboardUpdatePinnedRefuse("TESTONLY-p", "r", "") != "Plugin 'TESTONLY-p' is pinned to r; run `hermes plugins install <source> --force --ref <40-character commit SHA>` to move it." {
		t.Fatal("empty source")
	}
	if !strings.Contains(DashboardUpdateNotGitRefuse("TESTONLY-p"), "is not a git checkout") {
		t.Fatal("not git")
	}
	cat := DashboardUpdateCatalogOK("TESTONLY-inst", "deadbeefcafebabe", false, []string{"TESTONLY-dep"}, []string{"TESTONLY-warn"}, map[string]any{
		"gateway_reloaded": true,
	})
	if cat["ok"] != true || cat["unchanged"] != false || cat["sha"] != "deadbeefcafebabe" {
		t.Fatalf("%#v", cat)
	}
	if cat["gateway_reloaded"] != true {
		t.Fatal("activated merge")
	}
	if !DashboardUpdateAlreadyUpToDate("Already up to date.\n") {
		t.Fatal("already")
	}
	if DashboardUpdateAlreadyUpToDate("Updating...") {
		t.Fatal("not already")
	}
	git := DashboardUpdateGitOK("TESTONLY-p", "Already up to date.", true, nil)
	if git["unchanged"] != true || git["output"] != "Already up to date." {
		t.Fatalf("%#v", git)
	}
	row := MapUnattendedApplyResult("TESTONLY-p", git, "", "")
	if row.Status != "current" {
		t.Fatalf("map current: %+v", row)
	}
	be := ServeBackendActivationFailed("HTTP 503")
	if be["ok"] != false || be["error"] != "HTTP 503" {
		t.Fatalf("%#v", be)
	}
	if InvalidBackendActivationResponse() != "Invalid backend activation response" {
		t.Fatal("invalid")
	}
}

func TestActivationHintLiveAndDeferredBranches(t *testing.T) {
	attached := PlanGoLiveAttach(map[string]any{
		"name": "TESTONLY-p", "key": "TESTONLY-p",
		"activated_now": map[string]any{"gateway_commands": []string{"c"}},
		"deferred":      map[string]any{"tools": []string{"t"}, "prompt": []string{"s"}},
	}, []MCPServerLiveFixture{
		{Name: "TESTONLY-mcp", Connected: true, Tools: []string{"a", "b"}},
		{Name: "TESTONLY-bad", Connected: false, Error: ""},
	}, []SkillLiveFixture{{Name: "sk"}})
	res := ActivatePluginNowResult(true, attached, false, "")
	hint := ActivationHint(res, true)
	if !strings.Contains(hint, "Live in open chats now: 2 MCP tools, 1 skills.") {
		t.Fatalf("live line: %q", hint)
	}
	if !strings.Contains(hint, "MCP server TESTONLY-bad not connected: unknown error") {
		t.Fatalf("disconnect: %q", hint)
	}
	if !strings.Contains(hint, "Gateway reloaded plugins — ") {
		t.Fatalf("reloaded: %q", hint)
	}
	if !strings.Contains(hint, "active in the running gateway now: gateway_commands") {
		t.Fatalf("now: %q", hint)
	}
	if !strings.Contains(hint, "tools (next session)") || !strings.Contains(hint, "system prompt (next session)") {
		t.Fatalf("deferred: %q", hint)
	}
}
