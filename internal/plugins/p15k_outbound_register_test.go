package plugins

import (
	"strings"
	"testing"
)

func TestPlanOutboundRegisterIdempotence(t *testing.T) {
	home := "/TESTONLY/home"
	cfg := map[string]any{
		"hooks": map[string]any{
			"outbound": []any{
				map[string]any{
					"url": "https://example.test/TESTONLY-a", "name": "TESTONLY-a",
					"events": []any{"pre_tool_call", "post_tool_call"}, "timeout": 10,
				},
				map[string]any{
					"url": "https://example.test/TESTONLY-b", "name": "TESTONLY-b",
					"events": []any{"on_session_start"},
				},
			},
		},
	}
	plan := PlanOutboundRegister(cfg, false, false, home, nil, OutboundSecretOpts{})
	if plan.Skip != SkipNone || len(plan.Targets) != 2 || len(plan.NewlyWired) != 3 {
		t.Fatalf("%+v", plan)
	}
	if len(plan.WiredTargets) != 2 {
		t.Fatalf("wired targets=%d", len(plan.WiredTargets))
	}
	for _, a := range plan.NewlyWired {
		if !strings.Contains(a.Info, "outbound webhook registered:") {
			t.Fatalf("%q", a.Info)
		}
	}
	// second pass idempotent
	plan2 := PlanOutboundRegister(cfg, false, false, home, plan.KeysAfter, OutboundSecretOpts{})
	if len(plan2.NewlyWired) != 0 || len(plan2.WiredTargets) != 0 {
		t.Fatalf("idempotent: %+v", plan2)
	}
	// safe mode
	plan3 := PlanOutboundRegister(cfg, false, true, home, nil, OutboundSecretOpts{})
	if plan3.Skip != SkipSafeModeEnv || plan3.SkipMsg != OutboundSafeModeSkipMessage() {
		t.Fatalf("%+v", plan3)
	}

	keys := plan.KeysAfter
	other := OutboundRegistrationKey("/other", "pre_tool_call", "https://example.test/TESTONLY-x")
	keys[other] = struct{}{}
	left := ForgetOutboundHomeKeys(home, keys)
	if len(left) != 1 {
		t.Fatalf("%v", left)
	}
	if _, ok := left[other]; !ok {
		t.Fatal("other home kept")
	}

	target := plan.Targets[0]
	ev := SelectOutboundEventsToWire(home, target, plan.KeysAfter)
	if len(ev) != 0 {
		t.Fatalf("already wired: %v", ev)
	}
	ev = SelectOutboundEventsToWire(home, target, nil)
	if len(ev) != 2 {
		t.Fatalf("%v", ev)
	}
}

func TestOutboundDeliveryRecordAndLogShapes(t *testing.T) {
	target := OutboundWebhookTarget{
		URL: "https://example.test/TESTONLY", Name: "TESTONLY-name",
		Timeout: 10, HasSecret: true, secret: "TESTONLY-secret",
		Events: []string{"pre_tool_call"},
	}
	body := []byte(`{"hook_event_name":"pre_tool_call"}`)
	rec := BuildOutboundDeliveryRecord("pre_tool_call", target, body, "deadbeef")
	if rec.Label != "TESTONLY-name" || rec.Timeout != 10 || rec.Headers["X-Hermes-Delivery"] != "deadbeef" {
		t.Fatalf("%+v", rec)
	}
	if _, ok := rec.Headers["X-Hermes-Signature-256"]; !ok {
		t.Fatal("signature header present")
	}
	if OutboundQueueFullWarning("pre_tool_call", "TESTONLY-name") !=
		"outbound webhook queue full (256 pending) — dropping pre_tool_call event for TESTONLY-name" {
		t.Fatal("queue full")
	}
	if OutboundDeliveryCrashedWarning("") != "outbound webhook delivery crashed (target=?)" {
		t.Fatal("crash")
	}
	rw := OutboundRedirectWarning("pre_tool_call", "TESTONLY-name", "HTTP 302", "https://example.test/TESTONLY-redirect")
	if !strings.Contains(rw, "redirects are not followed") || !strings.Contains(rw, "TESTONLY-redirect") {
		t.Fatalf("%q", rw)
	}
	if !strings.Contains(OutboundRejectedWarning("pre_tool_call", "TESTONLY-name", "HTTP 401"), "not retrying") {
		t.Fatal("reject")
	}
	if !strings.Contains(OutboundDeliveryFailedWarning(OutboundMaxDeliveryAttempts, "pre_tool_call", "TESTONLY-name", "HTTP 503"), "attempt(s)") {
		t.Fatal("failed")
	}
	if ClassifyOutboundHTTPStatus(204) != "success" || ClassifyOutboundHTTPStatus(302) != "redirect" ||
		ClassifyOutboundHTTPStatus(404) != "reject" || ClassifyOutboundHTTPStatus(503) != "retryable" {
		t.Fatal("classify")
	}
	if ShouldRetryOutboundAttempt(1, 2, "retryable") != true || ShouldRetryOutboundAttempt(2, 2, "retryable") != false {
		t.Fatal("retry")
	}
	if ShouldRetryOutboundAttempt(1, 2, "reject") {
		t.Fatal("no retry reject")
	}
}
