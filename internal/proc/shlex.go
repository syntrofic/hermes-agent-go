package proc

import "errors"

// ErrNoClosingQuotation and ErrNoEscapedCharacter carry Python shlex's ValueError texts.
var (
	ErrNoClosingQuotation = errors.New("No closing quotation")
	ErrNoEscapedCharacter = errors.New("No escaped character")
)

func shlexSpace(c rune) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

// ShlexSplit is Python shlex.split(s) (posix=True, comments=False): whitespace splits words,
// single quotes are literal, double quotes honour \" and \\ only, a bare backslash escapes
// the next character, and a quoted empty string is a word.
func ShlexSplit(s string) ([]string, error) {
	var out []string
	var tok []rune
	inTok, quoted := false, false
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case shlexSpace(c):
			if inTok {
				out = append(out, string(tok))
				tok, inTok, quoted = tok[:0], false, false
			}
		case c == '\'':
			inTok, quoted = true, true
			j := i + 1
			for j < len(rs) && rs[j] != '\'' {
				tok = append(tok, rs[j])
				j++
			}
			if j >= len(rs) {
				return nil, ErrNoClosingQuotation
			}
			i = j
		case c == '"':
			inTok, quoted = true, true
			j := i + 1
			for ; j < len(rs) && rs[j] != '"'; j++ {
				if rs[j] == '\\' {
					if j+1 >= len(rs) {
						return nil, ErrNoClosingQuotation
					}
					if n := rs[j+1]; n == '"' || n == '\\' {
						tok = append(tok, n)
						j++
						continue
					}
				}
				tok = append(tok, rs[j])
			}
			if j >= len(rs) {
				return nil, ErrNoClosingQuotation
			}
			i = j
		case c == '\\':
			if i+1 >= len(rs) {
				return nil, ErrNoEscapedCharacter
			}
			inTok = true
			tok = append(tok, rs[i+1])
			i++
		default:
			inTok = true
			tok = append(tok, c)
		}
	}
	if inTok || quoted {
		out = append(out, string(tok))
	}
	return out, nil
}
