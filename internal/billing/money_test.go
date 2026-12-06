package billing

import "testing"

func TestFormatMoney(t *testing.T) {
	s := "3.40"
	if got := FormatMoney(&s); got != "$3.40" {
		t.Fatalf("got %q", got)
	}
	w := "10"
	if got := FormatMoney(&w); got != "$10" {
		t.Fatalf("got %q", got)
	}
	if got := FormatMoney(nil); got != "—" {
		t.Fatalf("got %q", got)
	}
}
