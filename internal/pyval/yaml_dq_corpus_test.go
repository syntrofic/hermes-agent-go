package pyval

import (
	"encoding/json"
	"os"
	"testing"
)

// TestYAMLDoubleQuotedMatchesOfficial replays hermes_yaml.safe_dump output recorded by
// scripts/gen_yaml_dq_corpus.py (ruamel write_double_quoted folding and escapes).
func TestYAMLDoubleQuotedMatchesOfficial(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/golden/yaml_dq_corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ Shape, S, YAML string }
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	bad := 0
	for i, c := range cases {
		var v any
		switch c.Shape {
		case "map":
			v = mapOf("k", c.S)
		case "nested":
			v = mapOf("aa", mapOf("bbb", c.S))
		default:
			v = mapOf("l", []any{c.S, mapOf("m", c.S)})
		}
		if got := YAMLDump(v) + "\n"; got != c.YAML {
			bad++
			if bad <= 5 {
				t.Errorf("case %d %s %q\n got: %q\nwant: %q", i, c.Shape, c.S, got, c.YAML)
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d/%d mismatches", bad, len(cases))
	}
}

func mapOf(k string, v any) *Map {
	m := NewMap()
	m.Set(k, v)
	return m
}
