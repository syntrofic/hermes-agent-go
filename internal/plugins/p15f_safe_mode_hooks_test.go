package plugins

import (
	"strings"
	"testing"
)

func TestSafeModeRegistrationGatesAndTruthy(t *testing.T) {
	if !IsTruthyValue(" YES ", false) || IsTruthyValue("no", false) || IsTruthyValue(nil, true) != true {
		t.Fatal("truthy")
	}
	getenv := func(k string) string {
		if k == "HERMES_SAFE_MODE" {
			return "1"
		}
		return ""
	}
	if !EnvVarEnabledFixture(getenv, "HERMES_SAFE_MODE", "") {
		t.Fatal("env")
	}
	cfg := map[string]any{
		"hooks": map[string]any{
			"pre_tool_call": []any{map[string]any{"command": "TESTONLY-hook.sh"}},
			"outbound": []any{map[string]any{
				"url": "https://example.test/TESTONLY", "events": []any{"pre_tool_call"},
			}},
		},
	}
	specs, complete, skip, msg := DecideShellHookRegistration(cfg, true, false)
	if skip != SkipSafeWorker || len(specs) != 0 || !complete || msg != "" {
		t.Fatalf("safe worker shell: %v %v %q", skip, specs, msg)
	}
	specs, _, skip, msg = DecideShellHookRegistration(cfg, false, true)
	if skip != SkipSafeModeEnv || msg != ShellHookSafeModeSkipMessage() || len(specs) != 0 {
		t.Fatalf("safe mode shell: %v %q %v", skip, msg, specs)
	}
	specs, _, skip, msg = DecideShellHookRegistration(cfg, false, false)
	if skip != SkipNone || len(specs) != 1 || specs[0].Command != "TESTONLY-hook.sh" {
		t.Fatalf("allow shell: %v %v", skip, specs)
	}
	_, skip, msg, _ = DecideOutboundRegistration(cfg, true, false, OutboundSecretOpts{})
	if skip != SkipSafeWorker || msg != "" {
		t.Fatalf("safe worker out: %v", skip)
	}
	_, skip, msg, _ = DecideOutboundRegistration(cfg, false, true, OutboundSecretOpts{})
	if skip != SkipSafeModeEnv || msg != OutboundSafeModeSkipMessage() {
		t.Fatalf("safe mode out: %v %q", skip, msg)
	}
	targets, skip, _, _ := DecideOutboundRegistration(cfg, false, false, OutboundSecretOpts{})
	if skip != SkipNone || len(targets) != 1 {
		t.Fatalf("allow out: %v %v", skip, targets)
	}
	_, skip, _, warns := DecideOutboundRegistration(map[string]any{
		"hooks": map[string]any{"outbound": "bad"},
	}, false, false, OutboundSecretOpts{})
	if skip != SkipNoTargets || len(warns) == 0 || !strings.Contains(warns[0], "must be a list") {
		t.Fatalf("bad outbound: %v %v", skip, warns)
	}
	if ShellHookCallbackShouldRun(true, true) || !ShellHookCallbackShouldRun(false, true) {
		t.Fatal("callback gate")
	}
	if OutboundCallbackShouldRun(true) || !OutboundCallbackShouldRun(false) {
		t.Fatal("outbound callback gate")
	}
	if HostFeatureUnknownKeyError("nope") != "unknown host feature 'nope'" {
		t.Fatal("host feature key")
	}
	if !strings.Contains(HostedShellHookRefusalMessage("A shell hook"), "shell hooks") {
		t.Fatal("refusal")
	}
}

func TestHooksListTypography(t *testing.T) {
	if !strings.Contains(HooksListEmptyBothMessage(), "No shell hooks or outbound webhooks") {
		t.Fatal("empty")
	}
	spec := ShellHookSpec{Event: "pre_tool_call", Command: "TESTONLY-hook.sh", Timeout: 60, HasMatcher: true, Matcher: "write_.*"}
	line := FormatShellHookListLine(spec, true)
	if !strings.Contains(line, "✓ allowed") || !strings.Contains(line, "matcher='write_.*'") {
		t.Fatalf("%q", line)
	}
	line = FormatShellHookListLine(spec, false)
	if !strings.Contains(line, "✗ not allowlisted") {
		t.Fatalf("%q", line)
	}
	ow := OutboundWebhookTarget{
		URL: "https://example.test/TESTONLY", Name: "TESTONLY-name",
		Events: []string{"pre_tool_call"}, Timeout: 10, HasSecret: false,
	}
	block := FormatOutboundWebhookListBlock(ow)
	if !strings.Contains(block, "UNSIGNED") || !strings.Contains(block, "TESTONLY-name") {
		t.Fatalf("%q", block)
	}
	ow.HasSecret = true
	if !strings.Contains(FormatOutboundWebhookListBlock(ow), "signed") {
		t.Fatal("signed")
	}
	lines := GroupShellHooksByEvent([]ShellHookSpec{
		{Event: "post_tool_call", Command: "TESTONLY-b.sh", Timeout: 5},
		{Event: "pre_tool_call", Command: "TESTONLY-a.sh", Timeout: 5},
	})
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "Configured shell hooks (2 total):") || !strings.Contains(joined, "[pre_tool_call]") {
		t.Fatalf("%q", joined)
	}
	info := ShellHookRegisteredInfo(ShellHookSpec{Event: "pre_tool_call", Command: "TESTONLY-hook.sh", Timeout: 30, FailClosed: true})
	if !strings.Contains(info, "fail_closed=True") || !strings.Contains(info, "matcher=None") {
		t.Fatalf("%q", info)
	}
	oinfo := OutboundWebhookRegisteredInfo("pre_tool_call", ow)
	if !strings.Contains(oinfo, "TESTONLY-name") {
		t.Fatalf("%q", oinfo)
	}
}
