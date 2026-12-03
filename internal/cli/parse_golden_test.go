package cli

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

type parseCase struct {
	Argv   []string       `json:"argv"`
	Code   int            `json:"code"`
	Stdout string         `json:"stdout"`
	Stderr string         `json:"stderr"`
	NS     map[string]any `json:"ns"`
}

func sameText(want, got string) bool {
	if strings.HasPrefix(want, "sha256:") {
		h := sha256.Sum256([]byte(got))
		return want == "sha256:"+hex.EncodeToString(h[:])
	}
	return want == got
}

// TestParseGolden replays argv cases recorded from the live Python parser
// (scripts/argparse_diff.py) and compares exit code, stdout, stderr and namespace.
func TestParseGolden(t *testing.T) {
	t.Setenv("COLUMNS", "100")
	root, err := Root()
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open("../../testdata/golden/argparse_cases.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	n, bad := 0, 0
	for sc.Scan() {
		var c parseCase
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		n++
		ns, ee := root.Parse(c.Argv)
		code, so, se := 0, "", ""
		var gotNS map[string]any
		if ee != nil {
			code, so, se = ee.Code, ee.Stdout, ee.Stderr
		} else {
			b, _ := json.Marshal(ns)
			json.Unmarshal(b, &gotNS)
		}
		if code != c.Code || !sameText(c.Stdout, so) || !sameText(c.Stderr, se) || !reflect.DeepEqual(c.NS, gotNS) {
			bad++
			if bad <= 5 {
				t.Errorf("argv %q: want code=%d out=%q err=%q ns=%v; got code=%d out=%q err=%q ns=%v", c.Argv, c.Code, c.Stdout, c.Stderr, c.NS, code, so, se, gotNS)
			}
		}
	}
	t.Logf("parse golden: %d cases, %d mismatches", n, bad)
	if bad > 0 {
		t.Fatalf("%d parse mismatches", bad)
	}
}
