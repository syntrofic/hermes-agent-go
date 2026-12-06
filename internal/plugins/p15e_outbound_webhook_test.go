package plugins

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseOutboundWebhookTargets(t *testing.T) {
	targets, warns := ParseOutboundWebhookTargets([]any{
		"not-a-map",
		map[string]any{"url": "ftp://example.test/x", "events": []any{"pre_tool_call"}},
		map[string]any{
			"url": "http://example.test/TESTONLY-hook",
			"events": []any{"pre_tool_call", "not_a_hook", "post_llm_call"},
			"matcher": "write_.*",
			"timeout": 999,
			"name": " TESTONLY-name ",
			"secret_env": "TESTONLY_WEBHOOK_SECRET",
		},
		map[string]any{
			"url": "https://example.test/TESTONLY-ok",
			"events": []any{"on_session_start"},
			"matcher": "x",
			"secret": "TESTONLY-inline-secret",
			"timeout": "bad",
		},
	}, OutboundSecretOpts{Env: map[string]string{"TESTONLY_WEBHOOK_SECRET": "TESTONLY-env-secret"}})

	foundHTTP := false
	foundUnknown := false
	foundMatcherIgnored := false
	for _, w := range warns {
		if strings.Contains(w, "plain http://") {
			foundHTTP = true
		}
		if strings.Contains(w, "unknown event") {
			foundUnknown = true
		}
		if strings.Contains(w, "matcher is only honored") {
			foundMatcherIgnored = true
		}
	}
	if !foundHTTP || !foundUnknown || !foundMatcherIgnored {
		t.Fatalf("warns=%v", warns)
	}
	if len(targets) != 2 {
		t.Fatalf("targets=%d %+v", len(targets), targets)
	}
	a := targets[0]
	if a.Label() != "TESTONLY-name" || a.Timeout != MaxOutboundTimeoutSeconds || !a.HasMatcher || !a.HasSecret {
		t.Fatalf("%+v", a)
	}
	if len(a.Events) != 2 || a.Events[0] != "pre_tool_call" {
		t.Fatalf("%v", a.Events)
	}
	b := targets[1]
	if b.HasMatcher || !b.HasSecret || b.Timeout != DefaultOutboundTimeoutSeconds {
		t.Fatalf("%+v", b)
	}
	// missing secret_env → unsigned warning, HasSecret false
	_, warns = ParseOutboundWebhookTarget(0, map[string]any{
		"url": "https://example.test/TESTONLY",
		"events": []any{"pre_tool_call"},
		"secret_env": "TESTONLY_MISSING",
	}, OutboundSecretOpts{})
	foundUnsigned := false
	for _, w := range warns {
		if strings.Contains(w, "UNSIGNED") && strings.Contains(w, "TESTONLY_MISSING") {
			foundUnsigned = true
		}
	}
	if !foundUnsigned {
		t.Fatalf("warns=%v", warns)
	}
}

func TestOutboundPayloadHeadersAndMatcher(t *testing.T) {
	target := OutboundWebhookTarget{
		URL: "https://example.test/TESTONLY", Name: "n",
		HasSecret: true, secret: "TESTONLY-secret",
		HasMatcher: true, Matcher: "write_.*",
		Events: []string{"pre_tool_call"}, Timeout: 10,
	}
	body, err := SerializeOutboundWebhookPayload("pre_tool_call", map[string]any{
		"tool_name": "write_file",
		"args":      map[string]any{"path": "TESTONLY-a.txt"},
		"session_id": "TESTONLY-sess",
	}, ShellPayloadOpts{Cwd: "/TESTONLY/cwd", Profile: "default"}, "deadbeef", "2026-01-01T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["hook_event_name"] != "pre_tool_call" || decoded["delivery_id"] != "deadbeef" || decoded["profile"] != "default" {
		t.Fatalf("%v", decoded)
	}
	headers := BuildOutboundDeliveryHeaders("pre_tool_call", "deadbeef", target, body)
	if headers["User-Agent"] != OutboundUserAgent || headers["X-Hermes-Delivery"] != "deadbeef" {
		t.Fatalf("%v", headers)
	}
	sig := headers["X-Hermes-Signature-256"]
	if !strings.HasPrefix(sig, "sha256=") || len(sig) != len("sha256=")+64 {
		t.Fatalf("bad sig shape")
	}
	if sig != OutboundHMACSignatureHeader("TESTONLY-secret", body) {
		t.Fatal("sig mismatch")
	}
	unsigned := OutboundWebhookTarget{URL: "https://example.test/TESTONLY"}
	if BuildOutboundDeliveryHeaders("x", "id", unsigned, body)["X-Hermes-Signature-256"] != "" {
		t.Fatal("unsigned must omit signature")
	}
	tool := "write_file"
	if !OutboundTargetShouldFire("pre_tool_call", target, &tool) {
		t.Fatal("should fire")
	}
	other := "read_file"
	if OutboundTargetShouldFire("pre_tool_call", target, &other) {
		t.Fatal("matcher miss")
	}
	if !OutboundTargetShouldFire("on_session_start", target, &other) {
		t.Fatal("non-tool event ignores matcher")
	}
	key := OutboundRegistrationKey("/TESTONLY/home", "pre_tool_call", target.URL)
	if key[2] != target.URL {
		t.Fatalf("%v", key)
	}
}
