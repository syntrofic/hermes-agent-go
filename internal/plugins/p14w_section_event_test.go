package plugins

import (
	"strings"
	"testing"
)

func TestAdmitPromptSectionTextSkips(t *testing.T) {
	id, plug := "demo", "TESTONLY-plug"
	text, warn, ok := AdmitPromptSectionText(id, plug, "  hello  ", 100)
	if !ok || text != "hello" || warn != "" {
		t.Fatalf("%q %q %v", text, warn, ok)
	}
	_, warn, ok = AdmitPromptSectionText(id, plug, 12, 100)
	if ok || !strings.Contains(warn, "returned int, not str; skipped") {
		t.Fatalf("%q", warn)
	}
	_, warn, ok = AdmitPromptSectionText(id, plug, "   ", 100)
	if ok || warn != "" {
		t.Fatal("blank silent")
	}
	marked := "x " + PluginSectionsStart + " y"
	_, warn, ok = AdmitPromptSectionText(id, plug, marked, 100)
	if ok || !strings.Contains(warn, "reserved persistence marker") {
		t.Fatalf("%q", warn)
	}
	_, warn, ok = AdmitPromptSectionText(id, plug, "abcdef", 5)
	want := "Plugin system prompt section demo (TESTONLY-plug) exceeded max_chars (6 > 5) and was skipped"
	if ok || warn != want {
		t.Fatalf("%q", warn)
	}
	raised := PromptSectionRaisedSkipWarning(id, plug, "boom")
	if raised != "Plugin system prompt section demo (TESTONLY-plug) raised and was skipped: boom" {
		t.Fatalf("%q", raised)
	}
}

func TestValidateEmitEventAndCaps(t *testing.T) {
	if HermesEventNamespace != "hermes" || EventEmitDepthCap != 8 || EventPendingCap != 64 {
		t.Fatal("consts")
	}
	if !ShouldDropEventForDepth(8) || ShouldDropEventForDepth(7) {
		t.Fatal("depth")
	}
	if !ShouldDropEventForPending(64) || ShouldDropEventForPending(63) {
		t.Fatal("pending")
	}
	w := EventRecursionCapWarning("foo")
	if !strings.Contains(w, "recursion cap (8)") || !strings.Contains(w, "'foo'") {
		t.Fatalf("%q", w)
	}
	w = EventPendingBudgetWarning("foo")
	if !strings.Contains(w, "pending budget (64)") {
		t.Fatalf("%q", w)
	}

	q, warn, err := ValidateEmitEventName("TESTONLY-plug", "ping")
	if q != "TESTONLY-plug:ping" || warn != "" || err != "" {
		t.Fatalf("%q %q %q", q, warn, err)
	}
	_, warn, err = ValidateEmitEventName("TESTONLY-plug", "hermes:x")
	if !strings.Contains(warn, "namespaced/reserved event 'hermes:x'") ||
		!strings.Contains(err, "prefix is reserved for core") {
		t.Fatalf("%q / %q", warn, err)
	}
	_, warn, err = ValidateEmitEventName("TESTONLY-plug", "")
	if !strings.Contains(warn, "invalid event name") || !strings.Contains(err, "non-empty event name") {
		t.Fatalf("%q / %q", warn, err)
	}
	_, warn, err = ValidateEmitEventName("TESTONLY-plug", nil)
	if !strings.Contains(warn, "None") {
		t.Fatalf("%q", warn)
	}
	if EmitPayloadTypeError("TESTONLY-plug") !=
		"Plugin 'TESTONLY-plug' emit() payload must be a dict or None" {
		t.Fatal("payload")
	}
	if SubscribeRequiresEventError("TESTONLY-plug") !=
		"Plugin 'TESTONLY-plug' subscribe() requires a non-empty event name" {
		t.Fatal("subscribe")
	}
}
