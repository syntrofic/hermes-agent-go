package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func p5cGolden(t *testing.T, name string) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "testdata", "golden", "p5c", name)
}

func TestFuzzyStrategyGoldens(t *testing.T) {
	b, err := os.ReadFile(p5cGolden(t, "fuzzy.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		ID             string   `json:"id"`
		Content        string   `json:"content"`
		OldString      string   `json:"old_string"`
		NewString      string   `json:"new_string"`
		ReplaceAll     bool     `json:"replace_all"`
		WantContent    string   `json:"want_content"`
		WantCount      int      `json:"want_count"`
		WantStrategy   *string  `json:"want_strategy"`
		WantError      *string  `json:"want_error"`
		WantHint       string   `json:"want_hint"`
		WantNotes      []string `json:"want_notes"`
		WantBoundary   *string  `json:"want_boundary"`
		AlreadyApplied bool     `json:"already_applied"`
	}
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) < 20 {
		t.Fatalf("expected a broad official case set, got %d", len(rows))
	}
	for _, row := range rows {
		t.Run(row.ID, func(t *testing.T) {
			got, notes := fuzzyFindAndReplaceNotes(row.Content, row.OldString, row.NewString, row.ReplaceAll)
			wantStrat := ""
			if row.WantStrategy != nil {
				wantStrat = *row.WantStrategy
			}
			if got.Strategy != wantStrat {
				t.Errorf("strategy got %q want %q", got.Strategy, wantStrat)
			}
			if got.Count != row.WantCount {
				t.Errorf("count got %d want %d", got.Count, row.WantCount)
			}
			wantErr := ""
			if row.WantError != nil {
				wantErr = *row.WantError
			}
			if got.Error != wantErr {
				t.Errorf("error got %q want %q", got.Error, wantErr)
			}
			if got.Content != row.WantContent {
				t.Errorf("content got %q want %q", got.Content, row.WantContent)
			}
			hint := formatNoMatchHint(got.Error, got.Count, row.OldString, row.Content)
			if row.WantHint == "" {
				if hint != "" {
					t.Errorf("hint got %q want empty", hint)
				}
			} else if !strings.Contains(hint, "Did you mean one of these sections?") {
				t.Errorf("hint missing official header: %q", hint)
			}
			if !equalStringSlice(notes, row.WantNotes) {
				t.Errorf("notes got %#v want %#v", notes, row.WantNotes)
			}
			if isAlreadyApplied(row.Content, row.OldString, row.NewString) != row.AlreadyApplied {
				t.Errorf("already_applied got %v want %v", !row.AlreadyApplied, row.AlreadyApplied)
			}
		})
	}
}

func equalStringSlice(a, b []string) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestPatchFuzzyStrategiesEndToEnd(t *testing.T) {
	env := p5env(t)
	// whitespace_normalized lands through the tool
	path := filepath.Join(env.Cwd, "code.py")
	if err := os.WriteFile(path, []byte("result = compute(a,  b) + tail\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Patch(map[string]any{"path": "code.py", "old_string": "compute(a, b)", "new_string": "compute(a, b, c)"}, env)
	m := asMap(t, got)
	if m["success"] != true {
		t.Fatalf("fuzzy patch failed %s", got)
	}
	body, _ := os.ReadFile(path)
	if string(body) != "result = compute(a, b, c) + tail\n" {
		t.Fatalf("body %q", body)
	}
	if m["strategy"] != "whitespace_normalized" {
		t.Fatalf("strategy %v", m["strategy"])
	}
	// V4A Update without hunks is a parse error
	got = Patch(map[string]any{"patch": "*** Begin Patch\n*** Update File: x\n*** End Patch\n"}, env)
	err, _ := asMap(t, got)["error"].(string)
	if !strings.Contains(err, "Parse error") {
		t.Fatalf("v4a %s", got)
	}
}
