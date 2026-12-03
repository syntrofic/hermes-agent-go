package dotenv

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseCases(t *testing.T) {
	cases := []struct {
		in   string
		want map[string]string
	}{
		{"FOO=bar\n", map[string]string{"FOO": "bar"}},
		{"export FOO=bar\n", map[string]string{"FOO": "bar"}},
		{"FOO=bar\n# c\nBAZ=qux\n", map[string]string{"FOO": "bar", "BAZ": "qux"}},
		{"FOO='bar baz'\n", map[string]string{"FOO": "bar baz"}},
		{"FOO=\"bar\\\"baz\"\n", map[string]string{"FOO": `bar"baz`}},
		{"FOO=bar#notcomment\n", map[string]string{"FOO": "bar#notcomment"}},
		{"FOO=bar # comment\n", map[string]string{"FOO": "bar"}},
		{"FOO=\n", map[string]string{"FOO": ""}},
		{"FOO= # c\n", map[string]string{"FOO": ""}},
		{"FOO=one\nFOO=two\n", map[string]string{"FOO": "two"}},
	}
	for _, c := range cases {
		got := Parse(c.in)
		if len(got) != len(c.want) {
			t.Errorf("%q: got %#v want %#v", c.in, got, c.want)
			continue
		}
		for k, v := range c.want {
			if got[k] != v {
				t.Errorf("%q: %s got %q want %q", c.in, k, got[k], v)
			}
		}
	}
}

func TestSaveRemove(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, ".env")
	if err := os.WriteFile(p, []byte("A=1\n# keep\nB=2\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := Save(p, "B", "three four"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if string(b) != "A=1\n# keep\nB=\"three four\"\n" {
		t.Fatalf("after save: %q", b)
	}
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0o640 {
		t.Fatalf("mode %o, want 0640", st.Mode().Perm())
	}
	ok, err := Remove(p, "A")
	if err != nil || !ok {
		t.Fatal(err, ok)
	}
	b, _ = os.ReadFile(p)
	if string(b) != "# keep\nB=\"three four\"\n" {
		t.Fatalf("after remove: %q", b)
	}
	p2 := filepath.Join(dir, "new.env")
	if err := Save(p2, "K", "v"); err != nil {
		t.Fatal(err)
	}
	st, _ = os.Stat(p2)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("new file mode %o", st.Mode().Perm())
	}
}

func TestQuote(t *testing.T) {
	if Quote("simple") != "simple" || Quote("a b") != `"a b"` || Quote(`a"b`) != `"a\"b"` {
		t.Fatalf("quote: %q %q %q", Quote("simple"), Quote("a b"), Quote(`a"b`))
	}
}
