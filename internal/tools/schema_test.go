package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultOneshotToolsMatchGolden(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "golden", "chat_request_oneshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Body struct {
			Tools []OpenAITool `json:"tools"`
		} `json:"body"`
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	got, err := OpenAITools(DefaultOneshotNames)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 18 || len(g.Body.Tools) != 18 {
		t.Fatalf("tool count got=%d golden=%d", len(got), len(g.Body.Tools))
	}
	for i := range got {
		if got[i].Function["name"] != g.Body.Tools[i].Function["name"] {
			t.Errorf("tools[%d] name %v vs %v", i, got[i].Function["name"], g.Body.Tools[i].Function["name"])
		}
		gb, _ := json.Marshal(got[i])
		wb, _ := json.Marshal(g.Body.Tools[i])
		if string(gb) != string(wb) {
			t.Errorf("tools[%d] schema mismatch for %v\n got %s\nwant %s", i, got[i].Function["name"], gb, wb)
		}
	}
}
