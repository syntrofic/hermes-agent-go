package redact

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"testing"
)

// TestRedactCorpusMatchesOfficial replays every text the official v0.23.6 redaction
// tests fed to redact_sensitive_text (scripts/redact_capture_plugin.py), re-run by
// scripts/gen_redact_corpus.py under six flag sets.
func TestRedactCorpusMatchesOfficial(t *testing.T) {
	f, err := os.Open("../../testdata/golden/redact_corpus.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		T string            `json:"t"`
		O map[string]string `json:"o"`
	}
	if err := json.NewDecoder(zr).Decode(&rows); err != nil {
		t.Fatal(err)
	}
	opt := func(o Options) func(string) string { return func(s string) string { return SensitiveText(s, o) } }
	modes := map[string]func(string) string{
		"N": opt(Options{}),
		"F": opt(Options{Force: true}),
		"U": opt(Options{Force: true, RedactURLCredentials: true}),
		"C": opt(Options{Force: true, CodeFile: true}),
		"R": opt(Options{Force: true, FileRead: true}),
		"S": opt(Options{Force: true, FileRead: true, SecretFile: true}),
		"O": func(s string) string { return CodeOutput(s, true) },
		"E": func(s string) string { return ForEgress(s, false, false) },
		"D": DerivedText,
	}
	for k, fn := range modes {
		k, fn := k, fn
		t.Run(k, func(t *testing.T) {
			t.Parallel()
			fails, shown := 0, 0
			for i, r := range rows {
				want, ok := r.O[k]
				if !ok {
					want = r.O["F"]
				}
				if got := fn(r.T); got != want {
					fails++
					if shown < 10 {
						shown++
						t.Errorf("row %d\n in: %q\ngot: %q\nwant:%q", i, trunc(r.T), trunc(got), trunc(want))
					}
				}
			}
			if fails > 0 {
				t.Errorf("%d of %d rows differ", fails, len(rows))
			}
		})
	}
}

func trunc(s string) string {
	if len(s) > 400 {
		return s[:400] + "…"
	}
	return s
}
