package tools

import (
	"regexp"
	"strings"
)

const ambiguousEscapeDriftPrefix = "Escape-drift detected:"

type ambiguousEscapeDriftError struct{ msg string }

func (e ambiguousEscapeDriftError) Error() string { return e.msg }

var backslashRunRe = regexp.MustCompile(`\\+`)
var quoteWithBackslashes = map[rune]*regexp.Regexp{
	'\'': regexp.MustCompile(`(\\*)'`),
	'"':  regexp.MustCompile(`(\\*)"`),
}

func halveBackslashRuns(s string) string {
	return backslashRunRe.ReplaceAllStringFunc(s, func(run string) string {
		return strings.Repeat(`\`, len(run)/2)
	})
}

func allBackslashRunsEven(s string) bool {
	for _, run := range backslashRunRe.FindAllString(s, -1) {
		if len(run)%2 != 0 {
			return false
		}
	}
	return true
}

func maybeCorrectBackslashDoubling(oldS, newS, content string) (string, string, error) {
	if !strings.Contains(oldS, `\`) || strings.Contains(content, oldS) {
		return oldS, newS, nil
	}
	if !allBackslashRunsEven(oldS) {
		return oldS, newS, nil
	}
	halved := halveBackslashRuns(oldS)
	if !strings.Contains(content, halved) {
		return oldS, newS, nil
	}
	if strings.Contains(newS, `\`) {
		return oldS, newS, ambiguousEscapeDriftError{
			msg: "Escape-drift detected: halving old_string's backslashes matches the file, " +
				"but correcting new_string could remove intentional backslashes. " +
				"Re-read the file and resend old_string/new_string with their intended escaping.",
		}
	}
	return halved, newS, nil
}

func stripSpuriousQuoteEscapes(s string) string {
	s = strings.ReplaceAll(s, `\'`, `'`)
	s = strings.ReplaceAll(s, `\"`, `"`)
	return s
}

func quoteEscapesAllSpurious(stringsIn ...string) bool {
	for _, quote := range []string{`'`, `"`} {
		touched := false
		for _, s := range stringsIn {
			if strings.Contains(s, `\`+quote) {
				touched = true
				break
			}
		}
		if !touched {
			continue
		}
		pat := quoteWithBackslashes[[]rune(quote)[0]]
		for _, s := range stringsIn {
			for _, m := range pat.FindAllStringSubmatch(s, -1) {
				if len(m[1]) != 1 {
					return false
				}
			}
		}
	}
	return true
}

func maybeCorrectQuoteEscaping(oldS, newS, content string) (string, string, error) {
	has := (strings.Contains(oldS, `\'`) && strings.Contains(newS, `\'`)) ||
		(strings.Contains(oldS, `\"`) && strings.Contains(newS, `\"`))
	if !has || strings.Contains(content, oldS) {
		return oldS, newS, nil
	}
	if !quoteEscapesAllSpurious(oldS, newS) {
		return oldS, newS, nil
	}
	strippedOld := stripSpuriousQuoteEscapes(oldS)
	if !strings.Contains(content, strippedOld) {
		return oldS, newS, nil
	}
	var unproven []string
	for _, q := range []string{`'`, `"`} {
		if strings.Contains(newS, `\`+q) && !strings.Contains(oldS, `\`+q) {
			unproven = append(unproven, `\`+q)
		}
	}
	if len(unproven) > 0 {
		shown := strings.Join(unproven, " and ")
		return oldS, newS, ambiguousEscapeDriftError{
			msg: "Escape-drift detected: removing the spurious quote escapes in old_string matches " +
				"the file, but new_string also contains " + shown + ", which old_string gives no evidence " +
				"for. Re-read the file and resend old_string/new_string with their intended escaping.",
		}
	}
	return strippedOld, stripSpuriousQuoteEscapes(newS), nil
}

// maybeCorrectEscapeDrift returns corrected old/new and a note, or an error when
// a verified correction would be ambiguous.
func maybeCorrectEscapeDrift(oldS, newS, content string) (string, string, string, error) {
	co, cn, err := maybeCorrectQuoteEscaping(oldS, newS, content)
	if err != nil {
		return oldS, newS, "", err
	}
	if co != oldS {
		return co, cn, "escape-drift auto-corrected: stripped a spurious backslash before a quote/apostrophe in old_string/new_string (a JSON-double-escaping wire artifact) before matching.", nil
	}
	co, cn, err = maybeCorrectBackslashDoubling(oldS, newS, content)
	if err != nil {
		return oldS, newS, "", err
	}
	if co != oldS {
		return co, cn, "escape-drift auto-corrected: halved doubled backslash runs in old_string before matching; new_string has no backslashes and was left unchanged.", nil
	}
	return oldS, newS, "", nil
}
