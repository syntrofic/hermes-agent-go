package rich

import (
	"strings"
	"unicode/utf8"
)

// Panel renders a rounded-border Rich Panel (NO_COLOR / markup-stripped body).
// width is the outer box width (typically Console width). subtitle is shown in the bottom border.
func Panel(body, title, subtitle string, width int) string {
	if width < 8 {
		width = 8
	}
	inner := width - 2 // between vertical borders
	var lines []string
	for _, ln := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		// strip simple markup tags for panel body (official prints Markup but we receive pre-stripped field lines)
		plain := stripSimpleMarkup(ln)
		for _, wrapped := range padWrap(plain, inner-2) { // 1 space pad each side
			lines = append(lines, "│ "+padRight(wrapped, inner-2)+" │")
		}
	}
	top := borderLine('╭', '╮', '─', title, width)
	bot := borderLine('╰', '╯', '─', subtitle, width)
	return top + "\n" + strings.Join(lines, "\n") + "\n" + bot + "\n"
}

func stripSimpleMarkup(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '[' {
			if j := strings.IndexByte(s[i:], ']'); j >= 0 {
				i += j + 1
				continue
			}
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		b.WriteRune(r)
		i += sz
	}
	return b.String()
}

func padWrap(s string, width int) []string {
	if width < 1 {
		width = 1
	}
	if s == "" {
		return []string{""}
	}
	var out []string
	for len(s) > 0 {
		if utf8.RuneCountInString(s) <= width {
			out = append(out, s)
			break
		}
		// cut by runes
		n, i := 0, 0
		for i < len(s) && n < width {
			_, sz := utf8.DecodeRuneInString(s[i:])
			i += sz
			n++
		}
		out = append(out, s[:i])
		s = s[i:]
	}
	return out
}

func padRight(s string, width int) string {
	n := utf8.RuneCountInString(s)
	if n >= width {
		return s
	}
	return s + strings.Repeat(" ", width-n)
}

func borderLine(left, right, fill rune, label string, width int) string {
	inner := width - 2
	if label == "" {
		return string(left) + strings.Repeat(string(fill), inner) + string(right)
	}
	// "─ title ─" centered
	lab := " " + label + " "
	labN := utf8.RuneCountInString(lab)
	if labN >= inner {
		lab = truncateRunes(lab, inner)
		labN = utf8.RuneCountInString(lab)
	}
	leftN := (inner - labN) / 2
	rightN := inner - labN - leftN
	return string(left) + strings.Repeat(string(fill), leftN) + lab + strings.Repeat(string(fill), rightN) + string(right)
}

func truncateRunes(s string, n int) string {
	i, c := 0, 0
	for i < len(s) && c < n {
		_, sz := utf8.DecodeRuneInString(s[i:])
		i += sz
		c++
	}
	return s[:i]
}
