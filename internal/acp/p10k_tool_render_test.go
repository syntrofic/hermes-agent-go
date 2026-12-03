package acp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestOfficialToolRenderTypography(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "official_tool_render.json"))
	if err != nil {
		t.Fatal(err)
	}
	var golden struct {
		Cases []struct {
			Name     string         `json:"name"`
			Tool     string         `json:"tool"`
			Args     map[string]any `json:"args"`
			Title    string         `json:"title"`
			Start    map[string]any `json:"start"`
			Result   *string        `json:"result"`
			Complete map[string]any `json:"complete"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}
	if len(golden.Cases) == 0 {
		t.Fatal("empty official goldens")
	}
	for _, c := range golden.Cases {
		c := c
		t.Run(c.Name, func(t *testing.T) {
			if got := buildToolTitle(c.Tool, c.Args); got != c.Title {
				t.Fatalf("title %q want %q", got, c.Title)
			}
			start := toolStart(toolCall{id: "id-" + c.Name, name: c.Tool, args: c.Args})
			assertJSONEq(t, "start", start, c.Start)
			if c.Complete != nil {
				result := ""
				if c.Result != nil {
					result = *c.Result
				}
				complete := toolComplete("id-"+c.Name, c.Tool, result, c.Args)
				assertJSONEq(t, "complete", complete, c.Complete)
			}
		})
	}
}

func assertJSONEq(t *testing.T, what string, got any, want map[string]any) {
	t.Helper()
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var gotMap map[string]any
	if err := json.Unmarshal(raw, &gotMap); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotMap, want) {
		gb, _ := json.MarshalIndent(gotMap, "", "  ")
		wb, _ := json.MarshalIndent(want, "", "  ")
		t.Fatalf("%s typography mismatch\ngot:\n%s\nwant:\n%s", what, gb, wb)
	}
}
