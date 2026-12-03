package tools

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

func addLineNumbers(content string, start, maxLine int) string {
	content = strings.TrimSuffix(content, "\n")
	lines := strings.Split(content, "\n")
	out := make([]string, len(lines))
	for i, line := range lines {
		body := line
		if maxLine > 0 && len(body) > maxLine {
			body = body[:maxLine] + "... [truncated]"
		}
		out[i] = fmt.Sprintf("%d|%s", start+i, body)
	}
	return strings.Join(out, "\n")
}

func applyCharBudget(content string, offset int, totalLines, maxChars int) (trimmed string, meta map[string]any) {
	meta = map[string]any{}
	trimmed, linesKept, trunc := truncateToCharBudget(content, maxChars)
	if !trunc {
		return content, nil
	}
	next := offset + linesKept
	hint := fmt.Sprintf(
		"Output truncated at the %s-char read budget after %d line(s) (showing lines %d-%d of %v). Use offset=%d to continue.",
		commaInt(maxChars), linesKept, offset, next-1, totalLines, next)
	first := trimmed
	if i := strings.IndexByte(trimmed, '\n'); i >= 0 {
		first = trimmed[:i]
	}
	if len(first) >= maxChars {
		meta["truncated_lines"] = true
		hint += " Note: the first line alone exceeded the budget and was clamped mid-line; its remainder is not retrievable via offset."
	}
	meta["truncated"] = true
	meta["truncated_by"] = "bytes"
	meta["next_offset"] = next
	meta["hint"] = hint
	return trimmed, meta
}

func truncateToCharBudget(content string, maxChars int) (string, int, bool) {
	if len(content) <= maxChars {
		n := 0
		if content != "" {
			n = strings.Count(content, "\n") + 1
		}
		return content, n, false
	}
	lines := strings.Split(content, "\n")
	var kept []string
	running := 0
	for _, line := range lines {
		addition := len(line)
		if len(kept) > 0 {
			addition++
		}
		if running+addition > maxChars {
			break
		}
		kept = append(kept, line)
		running += addition
	}
	if len(kept) == 0 {
		if len(lines[0]) > maxChars {
			kept = append(kept, lines[0][:maxChars])
		} else {
			kept = append(kept, lines[0])
		}
	}
	return strings.Join(kept, "\n"), len(kept), true
}

func commaInt(n int) string {
	s := strconv.Itoa(n)
	if n < 0 {
		s = s[1:]
	}
	var b strings.Builder
	pre := len(s) % 3
	if pre == 0 && len(s) > 0 {
		pre = 3
	}
	b.WriteString(s[:pre])
	for i := pre; i < len(s); i += 3 {
		b.WriteByte(',')
		b.WriteString(s[i : i+3])
	}
	if n < 0 {
		return "-" + b.String()
	}
	return b.String()
}

func dirRow(size int64, mtime, name, typ, target string) string {
	display := name
	if typ == "dir" {
		display += "/"
	}
	if typ == "link" && target != "" {
		display += " -> " + target
	}
	if !isPrintable(display) {
		display = strconv.Quote(display) // close to repr(); tests mainly check names
	}
	return fmt.Sprintf("%10d  %s  %s", size, mtime, display)
}

func isPrintable(s string) bool {
	for _, r := range s {
		if r == '\n' || r == '\r' || !unicode.IsPrint(r) && !unicode.IsSpace(r) {
			return false
		}
		if r == '\n' || r == '\r' {
			return false
		}
	}
	return !strings.ContainsAny(s, "\n\r")
}
