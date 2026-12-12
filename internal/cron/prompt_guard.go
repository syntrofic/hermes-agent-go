package cron

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dlclark/regexp2"
)

//go:embed prompt_guard.json
var promptGuardData []byte

type promptRule struct {
	ID, Pattern, Remedy string
	linear              *regexp.Regexp
	look                *regexp2.Regexp
}
type promptGuard struct {
	Rules                      []promptRule
	Flags, Invisible, Negation string
	neg                        *regexp2.Regexp
}

var promptPatterns = sync.OnceValue(func() *promptGuard {
	var g promptGuard
	if e := json.Unmarshal(promptGuardData, &g); e != nil {
		panic(e)
	}
	compile := func(expr string) *regexp2.Regexp {
		r := regexp2.MustCompile(expr, regexp2.IgnoreCase)
		r.MatchTimeout = 150 * time.Millisecond
		return r
	}
	g.neg = compile(g.Negation)
	for i := range g.Rules {
		rule := &g.Rules[i]
		if rule.ID == "forget_rules" {
			rule.look = compile(rule.Pattern)
			continue
		}
		expr := strings.NewReplacer(`\w`, `[\p{L}\p{N}_]`, `\s`, `[\s\p{Z}\x{0085}\v]`, `[^\s`, `[^\s\p{Z}\x{0085}\v`).Replace(rule.Pattern)
		rule.linear = regexp.MustCompile("(?i)" + expr)
	}
	return &g
})

func emojiJoined(text []rune, i int) bool {
	emoji := func(dir int) bool {
		for pos := i + dir; pos >= 0 && pos < len(text); pos += dir {
			c := text[pos]
			if c == 0xfe0f {
				continue
			}
			return c >= 0x1f000 && c <= 0x1ffff || c >= 0x2600 && c <= 0x27bf || c >= 0x2300 && c <= 0x23ff || c == 0x20e3
		}
		return false
	}
	return emoji(-1) && emoji(1)
}

// CheckPrompt applies the same authored-prompt checks to dashboard and RPC
// submissions. It is intentionally separate from checks on expanded skill text.
func CheckPrompt(text string) error {
	g := promptPatterns()
	if strings.ContainsAny(text, g.Invisible) {
		for _, flag := range strings.Split(g.Flags, "|") {
			text = strings.ReplaceAll(text, flag, "🏴")
		}
		chars := []rune(text)
		for i, c := range chars {
			if strings.ContainsRune(g.Invisible, c) && !(c == 0x200d && emojiJoined(chars, i)) {
				return fmt.Errorf("Blocked: prompt contains invisible unicode U+%04X (possible injection).", c)
			}
		}
	}
	for _, rule := range g.Rules {
		var match bool
		if rule.look != nil {
			masked, e := g.neg.Replace(text, "$1      ", -1, -1)
			if e == nil {
				match, e = rule.look.MatchString(masked)
			}
			if e != nil {
				return errors.New("Blocked: prompt scan timed out.")
			}
		} else {
			match = rule.linear.MatchString(text)
		}
		if match {
			return fmt.Errorf("Blocked: prompt matches threat pattern '%s'. Cron prompts must not contain injection or exfiltration payloads.%s", rule.ID, rule.Remedy)
		}
	}
	return nil
}
