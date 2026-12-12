package redact

import (
	"encoding/json"
	"os"
	"testing"
)

func TestDebugSupportMatchesOfficial(t *testing.T) {
	data, e := os.ReadFile("../../testdata/golden/diagnostics.json")
	if e != nil {
		t.Fatal(e)
	}
	var doc struct{ Redaction [][2]string }
	if e = json.Unmarshal(data, &doc); e != nil || len(doc.Redaction) != 14 {
		t.Fatalf("fixture: %v", e)
	}
	for _, row := range doc.Redaction {
		if got := DebugSupportText(row[0]); got != row[1] {
			t.Errorf("%q got %q want %q", row[0], got, row[1])
		}
	}
}
