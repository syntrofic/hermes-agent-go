package store

import (
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func TestToolEmojiOverridesTypography(t *testing.T) {
	msg := bridgeLabelFixture(t)

	// Empty / nil overrides keep official built-in emoji typography (P10y / P11a).
	for _, overrides := range []map[string]string{nil, {}} {
		projected := ProjectForDisplay([]*pyval.Map{msg}, DisplayProjectOpts{
			InlineImages: true,
			ToolEmojis:   overrides,
		})
		if len(projected) != 1 {
			t.Fatalf("row count %d", len(projected))
		}
		labels := mustToolCallLabels(t, projected[0])
		assertEmoji(t, firstLabelPayload(t, labels, "call-search"), "🔎")
		assertEmoji(t, firstLabelPayload(t, labels, "call-describe"), "📖")
		bridge := labelPayloads(t, labels, "call-bridge")
		if len(bridge) != 2 {
			t.Fatalf("tool_call label count %d", len(bridge))
		}
		assertEmoji(t, bridge[0], "🔗")
		assertEmoji(t, bridge[1], "🔌")
		if v, _ := bridge[0].Get("name"); v != "connectors__github__list_issues" {
			t.Fatal("connector name typography")
		}
		if v, _ := bridge[1].Get("name"); v != "mcp__demo__search" {
			t.Fatal("mcp name typography")
		}
		if _, ok := labels.Get("call-term"); ok {
			t.Fatal("non-bridge tool_calls must not invent labels")
		}
	}

	// Non-empty fixture map: official tool_labels_for_call replaces emoji when
	// label.name is a key. Unknown keys are ignored; as_payload shape unchanged.
	overrides := map[string]string{
		"tool_search":                     "🧪",
		"tool_describe":                   "📎",
		"connectors__github__list_issues": "⚔",
		"mcp__demo__search":               "🛠",
		"terminal":                        "💣", // non-bridge; must not invent a label
	}
	projected := ProjectForDisplay([]*pyval.Map{msg}, DisplayProjectOpts{
		InlineImages: true,
		ToolEmojis:   overrides,
	})
	labels := mustToolCallLabels(t, projected[0])
	search := firstLabelPayload(t, labels, "call-search")
	assertEmoji(t, search, "🧪")
	if v, _ := search.Get("app"); v != "Searching tools" {
		t.Fatal("tool_search app typography must stay")
	}
	if v, _ := search.Get("action"); v != "TESTONLY weather" {
		t.Fatal("tool_search action typography must stay")
	}
	if v, _ := search.Get("text"); v != "Searching tools · TESTONLY weather" {
		t.Fatal("tool_search text typography must stay")
	}
	if v, _ := search.Get("kind"); v != "tool" {
		t.Fatal("tool_search kind typography")
	}
	describe := firstLabelPayload(t, labels, "call-describe")
	assertEmoji(t, describe, "📎")
	if v, _ := describe.Get("action"); v != "1 tool" {
		t.Fatal("tool_describe action typography")
	}
	bridge := labelPayloads(t, labels, "call-bridge")
	assertEmoji(t, bridge[0], "⚔")
	assertEmoji(t, bridge[1], "🛠")
	if v, _ := bridge[0].Get("kind"); v != "connector" {
		t.Fatal("connector kind typography")
	}
	if v, _ := bridge[1].Get("kind"); v != "mcp" {
		t.Fatal("mcp kind typography")
	}
	if _, ok := labels.Get("call-term"); ok {
		t.Fatal("non-bridge override must not invent labels")
	}

	// Partial override: only matching names change.
	partial := map[string]string{"tool_search": "🎯"}
	projected = ProjectForDisplay([]*pyval.Map{msg}, DisplayProjectOpts{
		InlineImages: true,
		ToolEmojis:   partial,
	})
	labels = mustToolCallLabels(t, projected[0])
	assertEmoji(t, firstLabelPayload(t, labels, "call-search"), "🎯")
	assertEmoji(t, firstLabelPayload(t, labels, "call-describe"), "📖")
	bridge = labelPayloads(t, labels, "call-bridge")
	assertEmoji(t, bridge[0], "🔗")
	assertEmoji(t, bridge[1], "🔌")
}

func TestToolEmojiOverridesDoNotInventFields(t *testing.T) {
	msg := bridgeLabelFixture(t)
	projected := ProjectForDisplay([]*pyval.Map{msg}, DisplayProjectOpts{
		InlineImages: true,
		ToolEmojis:   map[string]string{"tool_search": "🧪"},
	})
	labels := mustToolCallLabels(t, projected[0])
	search := firstLabelPayload(t, labels, "call-search")
	wantKeys := []string{"kind", "app", "action", "emoji", "text", "name", "preview"}
	if len(search.Keys) != len(wantKeys) {
		t.Fatalf("as_payload key count typography: %v", search.Keys)
	}
	for i, k := range wantKeys {
		if search.Keys[i] != k {
			t.Fatalf("as_payload key order typography: %v", search.Keys)
		}
	}
	if _, ok := projected[0].Get("spinner"); ok {
		t.Fatal("must not invent unofficial fields")
	}
}

func bridgeLabelFixture(t *testing.T) *pyval.Map {
	t.Helper()
	searchArgs := mustJSONMap(t, `{"queries":["TESTONLY weather"]}`)
	describeArgs := mustJSONMap(t, `{"names":["terminal"]}`)
	callArgs := mustJSONMap(t, `{"calls":[{"name":"connectors__github__list_issues"},{"name":"mcp__demo__search"}]}`)
	toolCalls := []any{
		toolCallMap("call-search", "tool_search", searchArgs),
		toolCallMap("call-describe", "tool_describe", describeArgs),
		toolCallMap("call-bridge", "tool_call", callArgs),
		toolCallMap("call-term", "terminal", mustJSONMap(t, `{"command":"ls"}`)),
	}
	msg := pyval.NewMap()
	msg.Set("role", "assistant")
	msg.Set("content", "")
	msg.Set("tool_calls", toolCalls)
	return msg
}

func toolCallMap(id, name string, args *pyval.Map) *pyval.Map {
	fn := pyval.NewMap()
	fn.Set("name", name)
	// Official wire often stores arguments as a JSON string; parseToolArgs also
	// accepts a mapping, which keeps this fixture Python-free.
	fn.Set("arguments", args)
	call := pyval.NewMap()
	call.Set("id", id)
	call.Set("type", "function")
	call.Set("function", fn)
	return call
}

func mustJSONMap(t *testing.T, s string) *pyval.Map {
	t.Helper()
	v, err := pyval.FromJSON([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	m, ok := v.(*pyval.Map)
	if !ok {
		t.Fatal("json map typography")
	}
	return m
}

func mustToolCallLabels(t *testing.T, msg *pyval.Map) *pyval.Map {
	t.Helper()
	raw, ok := msg.Get("tool_call_labels")
	if !ok {
		t.Fatal("missing tool_call_labels")
	}
	labels, ok := raw.(*pyval.Map)
	if !ok {
		t.Fatal("tool_call_labels typography")
	}
	return labels
}

func labelPayloads(t *testing.T, labels *pyval.Map, callID string) []*pyval.Map {
	t.Helper()
	raw, ok := labels.Get(callID)
	if !ok {
		t.Fatalf("missing %s", callID)
	}
	arr, ok := raw.([]any)
	if !ok || len(arr) == 0 {
		t.Fatalf("%s typography", callID)
	}
	out := make([]*pyval.Map, 0, len(arr))
	for _, item := range arr {
		m, ok := item.(*pyval.Map)
		if !ok {
			t.Fatalf("%s entry typography", callID)
		}
		out = append(out, m)
	}
	return out
}

func firstLabelPayload(t *testing.T, labels *pyval.Map, callID string) *pyval.Map {
	t.Helper()
	return labelPayloads(t, labels, callID)[0]
}

func assertEmoji(t *testing.T, label *pyval.Map, want string) {
	t.Helper()
	if v, _ := label.Get("emoji"); v != want {
		t.Fatalf("emoji typography: want %q got %v", want, v)
	}
}
