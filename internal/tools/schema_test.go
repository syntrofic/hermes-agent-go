package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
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

func TestAllRegistryAndPromptSchemas(t *testing.T) {
	root := filepath.Join("..", "..", "testdata", "golden")
	data, err := os.ReadFile(filepath.Join(root, "tools_registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	var registry map[string]struct {
		Schema map[string]any `json:"schema"`
	}
	if err := json.Unmarshal(data, &registry); err != nil {
		t.Fatal(err)
	}
	if len(registry) != 60 {
		t.Fatalf("v0.23.6 registry size = %d", len(registry))
	}
	available := map[string]bool{}
	for _, name := range Names() {
		available[name] = true
	}
	for name, entry := range registry {
		if !available[name] {
			t.Errorf("%s missing from tool catalog", name)
		}
		got, err := RegistryFunction(name)
		if err != nil || !reflect.DeepEqual(got, entry.Schema) {
			t.Errorf("registry %s mismatch: %v", name, err)
		}
		tools, err := OpenAITools([]string{name})
		if err != nil || len(tools) != 1 || tools[0].Function["name"] != name {
			t.Errorf("cannot request %s: %v", name, err)
		}
	}
	files, err := filepath.Glob(filepath.Join(root, "prompt_surface", "tools", "*.json"))
	if err != nil || len(files) != 24 {
		t.Fatalf("prompt snapshots: %d, %v", len(files), err)
	}
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var want map[string]any
		if err := json.Unmarshal(b, &want); err != nil {
			t.Fatal(err)
		}
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		got, err := LoadFunction(name)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("prompt %s mismatch: %v", name, err)
		}
	}
}
