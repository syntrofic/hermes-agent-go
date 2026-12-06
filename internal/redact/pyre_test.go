package redact

import (
	"strings"
	"testing"
)

func TestAllDumpedPatternsCompile(t *testing.T) {
	for _, full := range allPatterns() {
		i := strings.Index(full, "|")
		src, fl := patSrc(full[:i], full[i+1:])
		if _, err := Compile(src, fl); err != nil {
			t.Errorf("%s: %v", full, err)
		}
	}
}

func TestPossessiveTranslation(t *testing.T) {
	for in, want := range map[string]string{
		`a++b`:              `(?>a+)b`,
		`[a-z]*+x`:          `(?>[a-z]*)x`,
		`(?:ab|c){1,512}+"`: `(?>(?:ab|c){1,512})"`,
		`(?P<q>x)(?P=q)`:    `(x)\k<1>`,
	} {
		got, err := translatePy(in)
		if err != nil || got != want {
			t.Errorf("%q -> %q (%v), want %q", in, got, err, want)
		}
	}
}
