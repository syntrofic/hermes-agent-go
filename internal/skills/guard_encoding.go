package skills

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"regexp"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

func normalizeSkillLines(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

func skillLineAt(s string) int {
	return 1 + strings.Count(normalizeSkillLines(s), "\n")
}

func decodedSkillViews(raw []byte, rel, suffix string) ([]string, []Finding) {
	b := bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	text := string(b)
	var out []Finding
	if !utf8.Valid(b) {
		for off, r := range text {
			if r != utf8.RuneError {
				continue
			}
			if _, n := utf8.DecodeRune(b[off:]); n == 1 {
				out = append(out, Finding{"invalid_utf8", "high", "injection", rel, skillLineAt(text[:off]), "non-UTF-8 bytes",
					"invalid UTF-8 decoded with replacement (possible encoding-obfuscated payload)"})
				break
			}
		}
		text = string([]rune(text))
	}
	views := []string{text}
	if suffix == ".py" {
		if codec, alternate, incomplete := skillSourceEncoding(b); codec != "" && (incomplete || alternate != text) {
			views = append(views, alternate)
			out = append(out, Finding{"non_utf8_source_encoding", "high", "obfuscation", rel, 1,
				"coding: " + codec, "Python source declares the " + codec + " encoding (possible encoding-obfuscated payload)"})
		}
	}
	if i := strings.IndexByte(text, 0); i >= 0 {
		views = append(views, strings.ReplaceAll(text, "\x00", ""))
		out = append(out, Finding{"nul_byte", "high", "obfuscation", rel, skillLineAt(text[:i]), "NUL byte",
			"NUL byte in a text file (possible pattern-splitting obfuscation)"})
	}
	return views, out
}

var skillCodingRE = regexp.MustCompile(`^[ \t\f]*#.*?coding[:=][ \t]*([-\w.]+)`)

// Python accepts an encoding cookie on line one, or line two after a blank
// line or comment. Scan the declared view in addition to the UTF-8 text.
func skillSourceEncoding(raw []byte) (string, string, bool) {
	lines := strings.SplitN(normalizeSkillLines(string(raw)), "\n", 3)
	for _, line := range lines[:min(2, len(lines))] {
		if s := strings.TrimSpace(line); s != "" && !strings.HasPrefix(s, "#") {
			break
		}
		m := skillCodingRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		name := m[1]
		normalized := strings.ReplaceAll(strings.ToLower(name), "_", "-")
		switch normalized {
		case "utf-8", "utf8", "utf-8-sig", "utf8-sig", "u8", "undefined":
			return "", "", false
		case "utf-7", "utf7", "u7":
			return name, decodeSkillUTF7(string(raw)), false
		case "latin1", "latin-1", "iso-8859-1", "iso-latin-1":
			if normalized != "latin1" {
				name = "iso-8859-1"
			}
		}
		// The single-byte view also preserves ASCII tokens when a codec is
		// unavailable. Keep an explicit finding for an undecodable declaration.
		var alt strings.Builder
		for _, b := range raw {
			alt.WriteRune(rune(b))
		}
		if alt.String() == string(raw) && normalized != "latin1" && normalized != "latin-1" && normalized != "iso-8859-1" && normalized != "iso-latin-1" && normalized != "ascii" && normalized != "us-ascii" {
			return name, alt.String(), true
		}
		return name, alt.String(), false
	}
	return "", "", false
}

func decodeSkillUTF7(s string) string {
	var out strings.Builder
	for len(s) > 0 {
		if s[0] != '+' {
			r := rune(s[0])
			if r >= 128 {
				r = utf8.RuneError
			}
			out.WriteRune(r)
			s = s[1:]
			continue
		}
		s = s[1:]
		if strings.HasPrefix(s, "-") {
			out.WriteByte('+')
			s = s[1:]
			continue
		}
		n := 0
		for n < len(s) && strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/", rune(s[n])) {
			n++
		}
		b, err := base64.RawStdEncoding.DecodeString(s[:n])
		if err != nil || n == 0 || len(b)%2 != 0 {
			out.WriteRune(utf8.RuneError)
		} else {
			units := make([]uint16, len(b)/2)
			for i := range units {
				units[i] = binary.BigEndian.Uint16(b[2*i:])
			}
			out.WriteString(string(utf16.Decode(units)))
		}
		s = strings.TrimPrefix(s[n:], "-")
	}
	return out.String()
}
