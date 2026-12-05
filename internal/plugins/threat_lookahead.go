package plugins

import (
	_ "embed"
	"encoding/json"
	"sync"
	"time"

	"github.com/dlclark/regexp2"
)

//go:embed data/threat_lookahead_patterns.json
var threatLookaheadJSON []byte

type lookaheadPatDef struct {
	ID       string `json:"id"`
	Severity string `json:"severity"`
	Category string `json:"category"`
	Pattern  string `json:"pattern"`
}

type compiledLookaheadPat struct {
	id, severity, category string
	re                     *regexp2.Regexp
}

var (
	compiledLookaheadOnce sync.Once
	compiledLookahead     []compiledLookaheadPat
	compileLookaheadErrs  []string
)

func compiledContentThreatsLookahead() []compiledLookaheadPat {
	compiledLookaheadOnce.Do(func() {
		var defs []lookaheadPatDef
		if err := json.Unmarshal(threatLookaheadJSON, &defs); err != nil {
			compileLookaheadErrs = append(compileLookaheadErrs, "json: "+err.Error())
			return
		}
		for _, p := range defs {
			re, err := regexp2.Compile(p.Pattern, regexp2.IgnoreCase)
			if err != nil {
				compileLookaheadErrs = append(compileLookaheadErrs, p.ID+": "+err.Error())
				continue
			}
			re.MatchTimeout = 250 * time.Millisecond
			compiledLookahead = append(compiledLookahead, compiledLookaheadPat{
				id: p.ID, severity: p.Severity, category: p.Category, re: re,
			})
		}
	})
	return compiledLookahead
}

// ThreatLookaheadCompileErrors lists lookahead pattern ids that failed compile.
func ThreatLookaheadCompileErrors() []string {
	compiledContentThreatsLookahead()
	return append([]string{}, compileLookaheadErrs...)
}

func lookaheadMatch(re *regexp2.Regexp, line string) bool {
	ok, err := re.MatchString(line)
	return err == nil && ok
}

// LookaheadPatternIDs returns official lookahead threat ids (sorted) for tests.
func LookaheadPatternIDs() []string {
	var defs []lookaheadPatDef
	_ = json.Unmarshal(threatLookaheadJSON, &defs)
	out := make([]string, 0, len(defs))
	for _, d := range defs {
		out = append(out, d.ID)
	}
	return out
}

