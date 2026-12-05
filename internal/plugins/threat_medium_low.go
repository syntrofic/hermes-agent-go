package plugins

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"sync"
	"time"

	"github.com/dlclark/regexp2"
)

//go:embed data/threat_medium_low_patterns.json
var threatMediumLowJSON []byte

type mediumLowPatDef struct {
	ID       string `json:"id"`
	Severity string `json:"severity"`
	Category string `json:"category"`
	Pattern  string `json:"pattern"`
}

type compiledMediumLowPat struct {
	id, severity, category string
	re2                    *regexp.Regexp
	reLook                 *regexp2.Regexp
}

var (
	compiledMediumLowOnce sync.Once
	compiledMediumLow     []compiledMediumLowPat
	compileMediumLowErrs  []string
)

func compiledContentThreatsMediumLow() []compiledMediumLowPat {
	compiledMediumLowOnce.Do(func() {
		var defs []mediumLowPatDef
		if err := json.Unmarshal(threatMediumLowJSON, &defs); err != nil {
			compileMediumLowErrs = append(compileMediumLowErrs, "json: "+err.Error())
			return
		}
		for _, p := range defs {
			pat := p.Pattern
			if !hasInlineCaseFlag(pat) {
				pat = "(?i)" + pat
			}
			if re, err := regexp.Compile(pat); err == nil {
				compiledMediumLow = append(compiledMediumLow, compiledMediumLowPat{
					id: p.ID, severity: p.Severity, category: p.Category, re2: re,
				})
				continue
			}
			// Official lookaround / backref patterns — same text via regexp2.
			re, err := regexp2.Compile(p.Pattern, regexp2.IgnoreCase)
			if err != nil {
				compileMediumLowErrs = append(compileMediumLowErrs, p.ID+": "+err.Error())
				continue
			}
			re.MatchTimeout = 250 * time.Millisecond
			compiledMediumLow = append(compiledMediumLow, compiledMediumLowPat{
				id: p.ID, severity: p.Severity, category: p.Category, reLook: re,
			})
		}
	})
	return compiledMediumLow
}

func hasInlineCaseFlag(pat string) bool {
	return len(pat) >= 4 && (pat[:4] == "(?i)" || pat[:4] == "(?i:")
}

// ThreatMediumLowCompileErrors lists medium/low pattern ids that failed compile.
func ThreatMediumLowCompileErrors() []string {
	compiledContentThreatsMediumLow()
	return append([]string{}, compileMediumLowErrs...)
}

// MediumLowPatternIDs returns unique medium/low threat ids.
func MediumLowPatternIDs() []string {
	var defs []mediumLowPatDef
	_ = json.Unmarshal(threatMediumLowJSON, &defs)
	seen := map[string]bool{}
	var out []string
	for _, d := range defs {
		if seen[d.ID] {
			continue
		}
		seen[d.ID] = true
		out = append(out, d.ID)
	}
	return out
}

func mediumLowMatch(p compiledMediumLowPat, line string) bool {
	if p.re2 != nil {
		return p.re2.MatchString(line)
	}
	if p.reLook != nil {
		return lookaheadMatch(p.reLook, line)
	}
	return false
}
