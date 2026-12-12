package cron

import (
	"encoding/json"
	"os"
	"testing"
)

func TestCronPromptGuardMatchesOfficial(t *testing.T) {
	raw, e := os.ReadFile("testdata/prompt_guard.json")
	if e != nil {
		t.Fatal(e)
	}
	var samples map[string]string
	if e = json.Unmarshal(raw, &samples); e != nil {
		t.Fatal(e)
	}
	for s, want := range samples {
		got := ""
		if e = CheckPrompt(s); e != nil {
			got = e.Error()
		}
		if got != want {
			t.Errorf("%q got %q, want %q", s, got, want)
		}
	}
}
