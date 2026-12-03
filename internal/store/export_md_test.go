package store

import (
	"encoding/json"
	"os"
	"testing"
)

func TestRenderSessionMarkdownAlphaGolden(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/golden/sessions_export_alpha.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var session map[string]any
	if err := json.Unmarshal(raw, &session); err != nil {
		t.Fatal(err)
	}
	got, err := RenderSessionMarkdown(session, "md", 1764806400.0)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("../../testdata/golden/sessions_export_alpha.md")
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("markdown mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}
