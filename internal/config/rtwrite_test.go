package config

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Known divergences from ruamel's full re-emission (D291): Go keeps the author's indentation.
var rtKnownGaps = map[string]bool{
	"indented_4":            true, // ruamel re-indents untouched blocks to 2/4/2
	"int_formats_unchanged": true, // ruamel re-emits a YAML 1.1 octal 010 as !!int '0o10'
}

func TestRoundTripMergeMatchesOfficial(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/golden/rtwrite/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name  string          `json:"name"`
		Src   *string         `json:"src"`
		State json.RawMessage `json:"state"`
		Want  string          `json:"want"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			if rtKnownGaps[c.Name] {
				t.Skip("documented divergence (D291)")
			}
			sv, err := pyval.FromJSON(c.State)
			if err != nil {
				t.Fatal(err)
			}
			src := ""
			created := true
			if c.Src != nil {
				src = *c.Src
				created = len(src) == 0 || len([]rune(src)) == 0
			}
			got, err := RoundTripMerge([]byte(src), sv.(*pyval.Map))
			if err != nil {
				t.Fatal(err)
			}
			out := string(got)
			if c.Src == nil || isBlank(src) {
				out += "#EXTRA\n"
			}
			_ = created
			if out != c.Want {
				os.WriteFile("/tmp/rt_got_"+c.Name, []byte(out), 0o644)
				os.WriteFile("/tmp/rt_want_"+c.Name, []byte(c.Want), 0o644)
				t.Errorf("got:\n%s\nwant:\n%s", out, c.Want)
			}
		})
	}
}

func isBlank(s string) bool {
	for _, r := range s {
		if r != ' ' && r != '\n' && r != '\t' && r != '\r' {
			return false
		}
	}
	return true
}
