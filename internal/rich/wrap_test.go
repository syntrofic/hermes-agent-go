package rich

import "testing"

// Text.wrap rstrip_end(width)s every divided line: trailing spaces that would stick out past
// the width are dropped, ones that fit are kept (rich 14, Console(width=w).print, no color).
func TestPrintWrapRstripEnd(t *testing.T) {
	for _, tc := range []struct {
		in   string
		w    int
		want string
	}{
		{"aaaa bbbb cccc", 9, "aaaa bbbb\ncccc\n"},
		{"one two  three", 7, "one two\nthree\n"},
		{"abc defg hi", 8, "abc defg\nhi\n"},
		{"abc defg hi", 9, "abc defg \nhi\n"},
	} {
		if got := Print(tc.in, tc.w); got != tc.want {
			t.Errorf("Print(%q, %d) = %q, want %q", tc.in, tc.w, got, tc.want)
		}
	}
}
