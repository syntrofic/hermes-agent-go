package config

import (
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func TestRoundTripMergeFreshReemitsFlowListInBlockStyle(t *testing.T) {
	src := []byte("# keep\nplugins:\n  enabled: [zeta, alpha]\n  other: [1, 2]\n")
	v, err := pyval.FromYAML(src)
	if err != nil {
		t.Fatal(err)
	}
	doc := v.(*pyval.Map)
	p := doc.M["plugins"].(*pyval.Map)
	p.Set("enabled", []any{"alpha", "zeta"})
	p.Set("other", []any{int64(1), int64(2), int64(3)})
	out, err := RoundTripMergeFresh(src, doc, "plugins.enabled")
	if err != nil {
		t.Fatal(err)
	}
	want := "# keep\nplugins:\n  enabled:\n    - alpha\n    - zeta\n  other: [1, 2, 3]\n"
	if string(out) != want {
		t.Fatalf("got %q want %q", out, want)
	}
}
