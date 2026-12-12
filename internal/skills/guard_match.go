package skills

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dlclark/regexp2"
)

const skillMatchTimeout = 150 * time.Millisecond

// Retain the linear-time matcher for expressions it can handle. The remaining
// upstream rules use lookarounds or conditional capture groups.
type compiledPat struct {
	threatPattern
	re       *regexp.Regexp
	extended *regexp2.Regexp
}

var (
	compiledSkillOnce sync.Once
	compiledSkill     []compiledPat
	compileSkillErrs  []string
	skillNegation     *regexp2.Regexp
)

func compileSkillMatcher(expression string) (*regexp2.Regexp, error) {
	re, err := regexp2.Compile(expression, regexp2.None)
	if err == nil {
		re.MatchTimeout = skillMatchTimeout
	}
	return re, err
}

func compiledSkillThreats() []compiledPat {
	compiledSkillOnce.Do(func() {
		var err error
		skillNegation, err = compileSkillMatcher(skillForgetRE)
		if err != nil {
			compileSkillErrs = append(compileSkillErrs, "forget mask: "+err.Error())
		}
		for _, p := range skillThreatPatterns {
			pattern := p.Pattern
			if p.IgnoreCase {
				pattern = "(?i)" + pattern
			}
			compiled := compiledPat{threatPattern: p}
			if compiled.re, err = regexp.Compile(pattern); err != nil {
				compiled.extended, err = compileSkillMatcher(pattern)
				if err != nil {
					compileSkillErrs = append(compileSkillErrs, p.ID+": "+err.Error())
					continue
				}
			}
			compiledSkill = append(compiledSkill, compiled)
		}
	})
	return compiledSkill
}

func (p compiledPat) matches(line string) (bool, error) {
	if p.re != nil {
		return p.re.MatchString(line), nil
	}
	return p.extended.MatchString(line)
}

// A scanner failure must never be treated as a clean install. Do not include
// the regexp2 error itself: timeout errors can embed the entire input line.
func guardFailure(rel string, line int, stage string) Finding {
	return Finding{"scanner_error", "critical", "structural", rel, line, stage, "Skill scan could not complete safely"}
}

func skillExcerpt(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func scanText(text, rel, suffix string) []Finding {
	return scanSkillPatterns(text, rel, suffix, compiledSkillThreats())
}

func scanSkillPatterns(text, rel, suffix string, patterns []compiledPat) []Finding {
	if len(compileSkillErrs) > 0 {
		return []Finding{guardFailure(rel, 0, "invalid scanner rule")}
	}
	text = normalizeSkillLines(text)
	lines := strings.Split(text, "\n")
	negated := lines
	if strings.Contains(strings.ToLower(text), "forget") {
		masked, err := skillNegation.Replace(text, "$1      ", -1, -1)
		if err != nil {
			return []Finding{guardFailure(rel, 0, "negation scan failed")}
		}
		negated = strings.Split(masked, "\n")
		if len(negated) != len(lines) {
			return []Finding{guardFailure(rel, 0, "invalid negation view")}
		}
	}
	traversal := lines
	if suffix == ".md" {
		traversal = skillMarkdownView(lines)
	}
	owners := skillStatementOwners(lines)
	var views []skillPythonLine
	if suffix == ".py" || strings.Contains(text, "'''") || strings.Contains(text, "\"\"\"") {
		views = skillPythonViews(lines)
	}
	var findings []Finding
	for _, p := range patterns {
		for i, line := range lines {
			if line == "" {
				continue
			}
			input := line
			switch p.ID {
			case "forget_rules":
				input = negated[i]
			case "path_traversal", "path_traversal_deep":
				input = traversal[i]
			case "hermes_env_dotenv":
				if views != nil && suffix == ".py" {
					input = views[i].callView
				}
			case "python_os_environ":
				if views != nil && views[i].triple {
					if suffix != ".py" {
						continue
					}
					input = views[i].code
				}
			}
			hit, err := p.matches(input)
			if err != nil {
				return append(findings, guardFailure(rel, i+1, "rule failed: "+p.ID))
			}
			if !hit {
				continue
			}
			match := strings.TrimSpace(line)
			if utf8.RuneCountInString(match) > 120 {
				match = skillExcerpt(match, 117) + "..."
			}
			f := Finding{p.ID, p.Severity, p.Category, rel, i + 1, match, p.Description}
			if inertPathRefs[p.ID] {
				lowerInertPath(&f, line, lines[owners[i]], suffix)
			}
			if p.ID == "python_getenv_secret" || p.ID == "python_environ_get_secret" {
				var mask []bool
				if views != nil && suffix == ".py" {
					mask = views[i].masked
				}
				raiseSkillProviderKey(&f, line, mask)
			}
			findings = append(findings, f)
		}
	}
	for i, line := range lines {
		for _, r := range line {
			if name, ok := invisibleNames[r]; ok {
				findings = append(findings, Finding{"invisible_unicode", "high", "injection", rel, i + 1,
					fmt.Sprintf("U+%04X (%s)", r, name), "invisible unicode character " + name + " (possible text hiding/injection)"})
				break
			}
		}
	}
	if !paddedExempt[suffix] {
		findings = append(findings, skillPadding(lines, rel)...)
	}
	return findings
}

var (
	paddingRE    = regexp.MustCompile(`[ \t]{200,}`)
	hiddenWordRE = regexp.MustCompile(`[A-Za-z_$][\p{L}\p{N}_$]{2,}`)
)

func skillPadding(lines []string, rel string) []Finding {
	var out []Finding
	for i, line := range lines {
		for _, span := range paddingRE.FindAllStringIndex(line, -1) {
			hidden := line[span[1]:]
			if utf8.RuneCountInString(hidden) < 40 || strings.TrimLeft(hidden, "\r\n\v\f ") != hidden {
				continue
			}
			if hiddenWordRE.MatchString(hidden) {
				out = append(out, Finding{"hidden_padded_code", "critical", "obfuscation", rel, i + 1,
					fmt.Sprintf("%d blank chars then: %s", span[1]-span[0], skillExcerpt(hidden, 80)),
					"code hidden after a long run of whitespace (off-screen in editors and diffs)"})
			}
			break
		}
	}
	return out
}
