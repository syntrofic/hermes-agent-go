package store

import "testing"

func TestStripThinkBlocksTypography(t *testing.T) {
	in := "Keep this.<tool_call>drop me</tool_call> Still here.\n<function name=\"terminal\">ls</function>\nMention <function> in prose."
	got := stripThinkBlocks(in)
	want := "Keep this. Still here.\n\nMention <function> in prose."
	if got != want {
		t.Fatalf("strip typography got %q want %q", got, want)
	}
}

func TestFenceRecalledContextTypography(t *testing.T) {
	in := "Checking the inbox.\n<memory-context>\nTESTONLY-recalled-note\n</memory-context>"
	got := fenceRecalledContext(in)
	if got != "Checking the inbox." {
		t.Fatalf("fence typography got %q", got)
	}
	inline := "see the <memory-context> tag in prose"
	if fenceRecalledContext(inline) != inline {
		t.Fatal("inline memory-context mention typography")
	}
}
