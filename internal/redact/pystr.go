package redact

import (
	"strings"
	"unicode"
)

// Python str predicates and helpers the official code relies on.

func pyIsSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0x1c, 0x1d, 0x1e, 0x1f, 0x85, 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

func pyStrip(s string) string  { return strings.TrimFunc(s, pyIsSpace) }
func pyRstrip(s string) string { return strings.TrimRightFunc(s, pyIsSpace) }

func isCased(r rune) bool { return unicode.IsUpper(r) || unicode.IsLower(r) || unicode.IsTitle(r) }

// pyIsUpperStr is str.isupper(): at least one cased char and none lowercase.
func pyIsUpperStr(s string) bool {
	cased := false
	for _, r := range s {
		if unicode.IsLower(r) || unicode.IsTitle(r) {
			return false
		}
		if isCased(r) {
			cased = true
		}
	}
	return cased
}

// pyIsLowerStr is str.islower().
func pyIsLowerStr(s string) bool {
	cased := false
	for _, r := range s {
		if unicode.IsUpper(r) || unicode.IsTitle(r) {
			return false
		}
		if isCased(r) {
			cased = true
		}
	}
	return cased
}

func pyIsAlphaStr(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsLetter(r) {
			return false
		}
	}
	return true
}

func pyIsDigitStr(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !pyIsDigit(r) {
			return false
		}
	}
	return true
}

// pyIsDigit approximates str.isdigit() per char: decimal digits plus the No digits
// (superscripts, circled digits) Python counts.
func pyIsDigit(r rune) bool {
	return unicode.IsDigit(r) || (unicode.Is(unicode.No, r) && (r >= 0xb2 && r <= 0xb9 || r >= 0x2070 && r <= 0x2089 || r >= 0x2460 && r <= 0x249b || r >= 0x24ea && r <= 0x24ff || r >= 0x2776 && r <= 0x2793))
}

func pyIsDecimal(r rune) bool { return unicode.Is(unicode.Nd, r) }

func pyCasefold(s string) string {
	return strings.ReplaceAll(strings.ToLower(s), "ß", "ss")
}

// pySplitlinesKeep is str.splitlines(keepends=True).
func pySplitlinesKeep(s string) []string {
	rs := []rune(s)
	var out []string
	start := 0
	for i := 0; i < len(rs); i++ {
		switch rs[i] {
		case '\n', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
			out = append(out, string(rs[start:i+1]))
			start = i + 1
		case '\r':
			if i+1 < len(rs) && rs[i+1] == '\n' {
				i++
			}
			out = append(out, string(rs[start:i+1]))
			start = i + 1
		}
	}
	if start < len(rs) {
		out = append(out, string(rs[start:]))
	}
	return out
}

func containsAny(s string, subs ...string) bool {
	for _, x := range subs {
		if strings.Contains(s, x) {
			return true
		}
	}
	return false
}

func hasAnyPrefix(s string, ps ...string) bool {
	for _, p := range ps {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func hasAnySuffix(s string, ps ...string) bool {
	for _, p := range ps {
		if strings.HasSuffix(s, p) {
			return true
		}
	}
	return false
}

func runeLen(s string) int { return len([]rune(s)) }

// rsub is s[a:b] in rune indices (Python slicing semantics for in-range bounds).
func rsub(rs []rune, a, b int) string {
	if a < 0 {
		a = 0
	}
	if b > len(rs) {
		b = len(rs)
	}
	if a >= b {
		return ""
	}
	return string(rs[a:b])
}

// pyFindRunes is str.find(sub, start, end) on runes (-1 when absent).
func pyFindRunes(rs []rune, sub string, start, end int) int {
	if end > len(rs) || end < 0 {
		end = len(rs)
	}
	sr := []rune(sub)
	for i := start; i+len(sr) <= end; i++ {
		ok := true
		for k := range sr {
			if rs[i+k] != sr[k] {
				ok = false
				break
			}
		}
		if ok {
			return i
		}
	}
	return -1
}

// pyRfindRunes is str.rfind(sub, start, end).
func pyRfindRunes(rs []rune, sub string, start, end int) int {
	if end > len(rs) || end < 0 {
		end = len(rs)
	}
	if start < 0 {
		start = 0
	}
	sr := []rune(sub)
	for i := end - len(sr); i >= start; i-- {
		ok := true
		for k := range sr {
			if rs[i+k] != sr[k] {
				ok = false
				break
			}
		}
		if ok {
			return i
		}
	}
	return -1
}

// b64DecodeLoose is CPython binascii.a2b_base64(strict_mode=False) with the
// standard (or URL-safe, pre-translated by the caller) alphabet.
func b64DecodeLoose(s string) ([]byte, bool) {
	const alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	var out []byte
	quad, pads := 0, 0
	var left uint
	for _, c := range []byte(s) {
		if c == '=' {
			if quad >= 2 {
				pads++
				if quad+pads >= 4 {
					return out, true
				}
			}
			continue
		}
		v := strings.IndexByte(alpha, c)
		if v < 0 {
			continue
		}
		pads = 0
		switch quad {
		case 0:
			left = uint(v)
			quad = 1
		case 1:
			out = append(out, byte(left<<2|uint(v)>>4))
			left = uint(v) & 0x0f
			quad = 2
		case 2:
			out = append(out, byte(left<<4|uint(v)>>2))
			left = uint(v) & 0x03
			quad = 3
		case 3:
			out = append(out, byte(left<<6|uint(v)))
			quad = 0
		}
	}
	if quad != 0 {
		return nil, false
	}
	return out, true
}
