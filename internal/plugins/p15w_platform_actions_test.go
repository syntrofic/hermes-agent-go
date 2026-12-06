package plugins

import (
	"strings"
	"testing"
)

func TestPlatformActionsContractConstants(t *testing.T) {
	if ActionsContractVersion != 1 {
		t.Fatalf("ACTIONS_CONTRACT_VERSION: got %d", ActionsContractVersion)
	}
	if PlatformActionsCapabilityID != "gateway.platform_actions" {
		t.Fatalf("CAPABILITY_ID: %q", PlatformActionsCapabilityID)
	}
}

func TestPlatformActionErrOKShapes(t *testing.T) {
	err := PlatformActionErr("capability_not_granted", "x")
	if err["ok"] != false || err["error"] != "capability_not_granted" || err["detail"] != "x" {
		t.Fatalf("err shape: %#v", err)
	}
	bare := PlatformActionErr("gateway_unavailable", "")
	if _, has := bare["detail"]; has {
		t.Fatalf("empty detail must omit key: %#v", bare)
	}
	ok := PlatformActionOK(map[string]any{"action": "add_reaction"})
	if ok["ok"] != true || ok["action"] != "add_reaction" {
		t.Fatalf("ok shape: %#v", ok)
	}
}

func TestPlatformActionsCapabilityNotGrantedTypography(t *testing.T) {
	detail := PlatformActionsCapabilityNotGrantedDetail("TESTONLY-plug")
	if !strings.Contains(detail, "lacks the") {
		t.Fatalf("detail missing lacks: %q", detail)
	}
	if !strings.Contains(detail, "'TESTONLY-plug'") {
		t.Fatalf("plugin !r missing: %q", detail)
	}
	if !strings.Contains(detail, "'gateway.platform_actions'") {
		t.Fatalf("capability !r missing: %q", detail)
	}
	if !strings.Contains(detail, "plugins.entries.TESTONLY-plug.allow_platform_actions") {
		t.Fatalf("allow path missing: %q", detail)
	}
	env := PlatformActionsCapabilityNotGrantedErr("TESTONLY-plug")
	if env["error"] != "capability_not_granted" {
		t.Fatalf("code: %#v", env)
	}
}

func TestPlanPlatformActionsGate(t *testing.T) {
	req := map[string]string{"chat_id": "1", "message_id": "2", "emoji": "👍"}
	if got := PlanPlatformActionsGate("TESTONLY-a", false, req); got == nil || got["error"] != "capability_not_granted" {
		t.Fatalf("ungranted: %#v", got)
	}
	bad := map[string]string{"chat_id": "1", "message_id": "  ", "emoji": "x"}
	got := PlanPlatformActionsGate("TESTONLY-a", true, bad)
	if got == nil || got["error"] != "invalid_argument" {
		t.Fatalf("empty arg: %#v", got)
	}
	detail, _ := got["detail"].(string)
	if !strings.Contains(detail, "message_id must be a non-empty string") {
		t.Fatalf("detail: %q", detail)
	}
	if PlanPlatformActionsGate("TESTONLY-a", true, req) != nil {
		t.Fatal("granted+valid should pass gate")
	}
}

func TestPlanPlatformActionsVerbFixtureChain(t *testing.T) {
	req := map[string]string{"chat_id": "c1", "message_id": "m1", "emoji": ":)"}
	plugin := "TESTONLY-pa"

	if got := PlanPlatformActionsVerb(plugin, "add_reaction", "telegram", false, req, true, true, true); got["error"] != "capability_not_granted" {
		t.Fatalf("cap: %#v", got)
	}
	if got := PlanPlatformActionsVerb(plugin, "add_reaction", "telegram", true, req, false, true, true); got["error"] != "gateway_unavailable" {
		t.Fatalf("gw: %#v", got)
	}
	unk := PlanPlatformActionsVerb(plugin, "add_reaction", "TESTONLY-weird", true, req, true, true, true)
	if unk["error"] != "unknown_platform" {
		t.Fatalf("unknown: %#v", unk)
	}
	if !strings.Contains(unk["detail"].(string), "'TESTONLY-weird'") {
		t.Fatalf("unknown detail: %#v", unk)
	}
	if got := PlanPlatformActionsVerb(plugin, "add_reaction", "telegram", true, req, true, false, true); got["error"] != "adapter_not_registered" {
		t.Fatalf("reg: %#v", got)
	}
	if got := PlanPlatformActionsVerb(plugin, "add_reaction", "discord", true, req, true, true, false); got["error"] != "adapter_disconnected" {
		t.Fatalf("disc: %#v", got)
	}
	ok := PlanPlatformActionsVerb(plugin, "add_reaction", "Telegram", true, req, true, true, true)
	if ok["ok"] != true || ok["action"] != "add_reaction" || ok["would_dispatch"] != true {
		t.Fatalf("dispatch placeholder: %#v", ok)
	}
	titleReq := map[string]string{"chat_id": "c", "thread_id": "t", "title": "hi"}
	ok2 := PlanPlatformActionsVerb(plugin, "set_thread_title", "discord", true, titleReq, true, true, true)
	if ok2["ok"] != true || ok2["action"] != "set_thread_title" {
		t.Fatalf("title: %#v", ok2)
	}
}

func TestPlatformActionRequiredAndSupported(t *testing.T) {
	if got := PlatformActionRequiredArgs("add_reaction"); len(got) != 3 {
		t.Fatalf("add_reaction args: %v", got)
	}
	if got := PlatformActionRequiredArgs("set_thread_title"); len(got) != 3 {
		t.Fatalf("set_thread_title args: %v", got)
	}
	if PlatformActionRequiredArgs("nope") != nil {
		t.Fatal("unknown verb args")
	}
	plats := PlatformActionsSupportedPlatforms("add_reaction")
	if len(plats) != 2 || plats[0] != "telegram" || plats[1] != "discord" {
		t.Fatalf("platforms: %v", plats)
	}
}

func TestPlatformActionAuditLine(t *testing.T) {
	okLine := PlatformActionAuditLine("TESTONLY-p", "add_reaction", "telegram", true, "")
	if okLine != "platform_action plugin=TESTONLY-p verb=add_reaction platform=telegram ok=true" {
		t.Fatalf("ok audit: %q", okLine)
	}
	errLine := PlatformActionAuditLine("TESTONLY-p", "add_reaction", "telegram", false, "capability_not_granted")
	if !strings.HasSuffix(errLine, "ok=false error=capability_not_granted") {
		t.Fatalf("err audit: %q", errLine)
	}
}
