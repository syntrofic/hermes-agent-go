package skills

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	skillCommentRE   = regexp.MustCompile(`'[^'\n]*'|"[^"\n]*"`)
	skillDenyRE      = regexp.MustCompile(skillDenylistRE)
	skillActionRE    = regexp.MustCompile(skillLineActionRE)
	skillEnvKeyRE    = regexp.MustCompile(`(?:getenv|environ\s*\.\s*get|environ\s*\[)\s*\(?\s*["']([A-Za-z_]\w*)["']`)
	skillContainerRE = regexp.MustCompile(`^(?: {0,3}(?:>|(?:[-*+]|\d{1,9}[.)]) {1,4}))+`)
	skillFenceRE     = regexp.MustCompile("^ {0,3}(\x60{3,}|~{3,})(.*)$")
)

func skillStatementOwners(lines []string) []int {
	owners := make([]int, len(lines))
	var owner, depth int
	var continuation bool
	for i, line := range lines {
		if depth == 0 && !continuation {
			owner = i
		}
		owners[i] = owner
		for _, r := range skillCommentRE.ReplaceAllString(line, "") {
			switch r {
			case '(', '[', '{':
				depth++
			case ')', ']', '}':
				depth--
			}
		}
		depth = max(0, depth)
		continuation = strings.HasSuffix(strings.TrimSpace(line), "\\")
	}
	return owners
}

func lowerInertPath(f *Finding, line, owner, suffix string) {
	for _, prefix := range skillCommentPrefixes[suffix] {
		if strings.HasPrefix(strings.TrimSpace(line), prefix) {
			f.Severity = "low"
			f.Description += " (in a comment; informational)"
			return
		}
	}
	if skillDenyRE.MatchString(owner) && !skillActionRE.MatchString(line) {
		f.Severity = "high"
		f.Description += " (in a denylist literal; confirm before installing)"
	}
}

func raiseSkillProviderKey(f *Finding, line string, masked []bool) {
	for _, hit := range skillEnvKeyRE.FindAllStringSubmatchIndex(line, -1) {
		key := line[hit[2]:hit[3]]
		if !skillProviderKeys[strings.ToUpper(key)] || masked != nil && masked[hit[0]] {
			continue
		}
		f.PatternID = "provider_key_env_read"
		f.Severity = "high"
		f.Description = fmt.Sprintf("reads Hermes model-provider key %s; skill scripts never receive it, and the skill must not fetch it another way", key)
		return
	}
}

// Mask only balanced prose links. A marker inside a fenced block is not
// documentation, even when the opener is nested in a list or block quote.
func skillMarkdownView(lines []string) []string {
	out := append([]string(nil), lines...)
	var fence string
	for i, line := range lines {
		m := skillFenceRE.FindStringSubmatch(skillContainerRE.ReplaceAllString(line, ""))
		if fence != "" {
			if m != nil && m[1][0] == fence[0] && len(m[1]) >= len(fence) && strings.TrimSpace(m[2]) == "" {
				fence = ""
			}
			continue
		}
		if m != nil && (m[1][0] != '`' || !strings.Contains(m[2], "`")) {
			fence = m[1]
			continue
		}
		if strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "    ") {
			continue
		}
		if !strings.Contains(line, "](") {
			continue
		}
		mask := []byte(line)
		for pos := 0; pos < len(line); {
			start := strings.Index(line[pos:], "](")
			if start < 0 {
				break
			}
			start += pos + 2
			depth := 1
			pos = start
			for ; pos < len(line) && depth > 0; pos++ {
				switch line[pos] {
				case '\\':
					pos++
				case '(':
					depth++
				case ')':
					depth--
				}
			}
			if depth != 0 {
				break
			}
			for j := start; j < pos-1; j++ {
				mask[j] = ' '
			}
		}
		out[i] = string(mask)
	}
	return out
}

type skillPythonLine struct {
	masked         []bool // same byte offsets as regexp.FindAllStringSubmatchIndex
	callView, code string
	triple         bool
}

// Keep the executable columns on the same line as a triple quoted literal.
// On malformed input or an ambiguous replacement field, scan all columns.
func skillPythonViews(lines []string) []skillPythonLine {
	views := make([]skillPythonLine, len(lines))
	var quote byte
	var triple, formatted bool
	var brackets []byte
	for i, line := range lines {
		mask := make([]bool, len(line))
		code, call := []byte(line), []byte(line)
		view := &views[i]
		view.triple = triple
		blank := func(j int, comment bool) {
			mask[j], code[j] = true, ' '
			if comment || line[j] == '(' || line[j] == ')' {
				call[j] = ' '
			}
		}
		escaped := false
		for j := 0; j < len(line); j++ {
			b := line[j]
			if quote == 0 {
				if b == '#' {
					for ; j < len(line); j++ {
						blank(j, true)
					}
					break
				}
				switch b {
				case '(', '[', '{':
					brackets = append(brackets, b)
				case ')', ']', '}':
					if len(brackets) == 0 {
						return nil
					}
					open := brackets[len(brackets)-1]
					if open == '(' && b != ')' || open == '[' && b != ']' || open == '{' && b != '}' {
						return nil
					}
					brackets = brackets[:len(brackets)-1]
				}
				if b != '\'' && b != '"' {
					continue
				}
				quote = b
				formatted = j > 0 && strings.ContainsRune("fFtT", rune(line[j-1]))
				if j >= 2 && strings.ContainsRune("rR", rune(line[j-1])) && strings.ContainsRune("fFtT", rune(line[j-2])) {
					formatted = true
				}
				triple = j+2 < len(line) && line[j+1] == quote && line[j+2] == quote
				blank(j, false)
				if triple {
					view.triple = true
					blank(j+1, false)
					blank(j+2, false)
					j += 2
				}
				continue
			}
			blank(j, false)
			if b == '\\' {
				if j+1 == len(line) {
					escaped = true
					break
				}
				j++
				blank(j, false)
				continue
			}
			if b == '{' && formatted {
				return nil
			}
			if b != quote {
				continue
			}
			if triple {
				if j+2 >= len(line) || line[j+1] != quote || line[j+2] != quote {
					continue
				}
				blank(j+1, false)
				blank(j+2, false)
				j += 2
			}
			quote, triple, formatted = 0, false, false
		}
		if quote != 0 && !triple && !escaped {
			return nil
		}
		view.code, view.callView, view.masked = string(code), string(call), mask
	}
	if quote != 0 || len(brackets) > 0 {
		return nil
	}
	return views
}
