package plugins

import (
	"strings"
	"testing"
)

func TestSystemPromptSectionIDAndFormat(t *testing.T) {
	if !IsValidSystemPromptSectionID("ok.section") || !IsValidSystemPromptSectionID("a") {
		t.Fatal("valid")
	}
	if IsValidSystemPromptSectionID("Bad") || IsValidSystemPromptSectionID("") ||
		IsValidSystemPromptSectionID(nil) || IsValidSystemPromptSectionID(12) ||
		IsValidSystemPromptSectionID("-bad") || IsValidSystemPromptSectionID(strings.Repeat("a", 129)) {
		t.Fatal("invalid")
	}
	if !IsValidSystemPromptSectionID(strings.Repeat("a", 128)) {
		t.Fatal("128 ok")
	}
	if !IsValidSystemPromptSectionPosition("after_memory") || IsValidSystemPromptSectionPosition("elsewhere") {
		t.Fatal("position")
	}
	got := FormatSystemPromptSection("demo.section", "hello")
	want := "## Plugin Context: demo.section\n<!-- hermes-plugin-section-chars:5 -->\n\nhello"
	if got != want {
		t.Fatalf("%q", got)
	}
	if FormatSystemPromptSections(nil) != "" {
		t.Fatal("empty")
	}
	container := FormatSystemPromptSections([]PromptSection{{ID: "a", Content: "x"}, {ID: "b", Content: "y"}})
	if !strings.HasPrefix(container, PluginSectionsStart+"\n") ||
		!strings.HasSuffix(container, "\n"+PluginSectionsEnd) ||
		!strings.Contains(container, "\n\n## Plugin Context: b\n") {
		t.Fatalf("%q", container)
	}
}

func TestSelectPromptSectionsBudgetAndStreamHold(t *testing.T) {
	// Aggregate budget: start+end+2 plus two large framed sections.
	big := strings.Repeat("x", 3000)
	secs := []PromptSection{
		{ID: "z-late", Content: big, Plugin: "p"},
		{ID: "a-first", Content: big, Plugin: "p"},
		{ID: "m-mid", Content: big, Plugin: "p2"},
	}
	kept, warns := SelectPromptSectionsWithinBudget(secs)
	if len(kept) < 1 || kept[0].ID != "a-first" {
		t.Fatalf("kept=%v", kept)
	}
	if len(warns) == 0 {
		t.Fatal("expected budget warnings")
	}
	for _, w := range warns {
		if !strings.Contains(w, "exceeded the aggregate session budget") &&
			!strings.Contains(w, "section-count budget") {
			t.Fatalf("%q", w)
		}
	}

	if !IsStreamHoldingHook(StreamHoldingHook) || IsStreamHoldingHook("pre_tool_call") {
		t.Fatal("stream hook const")
	}
	hold := NewPluginRegistration("hook", StreamHoldingHook, "TESTONLY-plug", nil, WithHoldStream(true))
	plain := NewPluginRegistration("hook", StreamHoldingHook, "other", nil)
	if !HoldsStreamFromRegistrations([]*PluginRegistration{plain, hold}) {
		t.Fatal("hold")
	}
	hold.Dispose()
	if HoldsStreamFromRegistrations([]*PluginRegistration{hold, plain}) {
		t.Fatal("disposed")
	}
	if SectionCountBudgetWarning("x") !=
		"Plugin system prompt section x exceeded the section-count budget (32) and was skipped" {
		t.Fatal("count warn")
	}
}
