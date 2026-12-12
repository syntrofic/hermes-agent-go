package skills

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const (
	PromptDescLimit    = 60
	promptDescLimitMax = 1024
)

var (
	clipTrailRE        = regexp.MustCompile(`[\s.,;:\-\x{2013}\x{2014}(/]+$`)
	lastWhitespaceRE   = regexp.MustCompile(`\s\S*$`)
	frontmatterFenceRE = regexp.MustCompile(`\n---\s*\n`)
)

// ParseFrontmatter is official parse_frontmatter: YAML between --- fences, BOM stripped,
// malformed YAML falls back to key:value lines.
func ParseFrontmatter(content string) (map[string]any, string) {
	content = strings.TrimPrefix(content, "\ufeff")
	if !strings.HasPrefix(content, "---") {
		return map[string]any{}, content
	}
	rest := content[3:]
	loc := frontmatterFenceRE.FindStringIndex(rest)
	if loc == nil {
		return map[string]any{}, content
	}
	yamlContent := rest[:loc[0]]
	body := rest[loc[1]:]
	front := map[string]any{}
	v, err := pyval.FromYAML([]byte(yamlContent))
	if err == nil {
		if m, ok := v.(*pyval.Map); ok && m != nil {
			for _, k := range m.Keys {
				if item, ok := m.Get(k); ok {
					front[k] = fromPy(item)
				}
			}
			return front, body
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(yamlContent), "\n") {
		if i := strings.Index(line, ":"); i >= 0 {
			front[strings.TrimSpace(line[:i])] = strings.TrimSpace(line[i+1:])
		}
	}
	return front, body
}

func fromPy(v any) any {
	switch x := v.(type) {
	case *pyval.Map:
		m := map[string]any{}
		if x == nil {
			return m
		}
		for _, k := range x.Keys {
			if item, ok := x.Get(k); ok {
				m[k] = fromPy(item)
			}
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = fromPy(e)
		}
		return out
	default:
		return v
	}
}

func NormalizeDescription(front map[string]any) string {
	raw, ok := front["description"]
	if !ok || raw == nil {
		return ""
	}
	s := strings.TrimSpace(fmt.Sprint(raw))
	return strings.Trim(s, `'"`)
}

// ClipDescription is official clip_skill_description.
func ClipDescription(desc string, limit int) string {
	if limit <= 0 {
		limit = PromptDescLimit
	}
	chars := []rune(desc)
	if len(chars) <= limit {
		return desc
	}
	if limit <= 3 {
		return string(chars[:limit])
	}
	head := string(chars[:limit-2])
	loc := lastWhitespaceRE.FindStringIndex(head)
	if loc == nil || loc[0] == 0 {
		return string(chars[:limit-3]) + "..."
	}
	cut := strings.TrimRightFunc(head[:loc[0]], func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(".,;:-–—(/", r)
	})
	// Official also strips a trailing run via _CLIP_TRAIL_RE.
	cut = clipTrailRE.ReplaceAllString(cut, "")
	return cut + "..."
}

func stringList(v any) []string {
	if v == nil {
		return nil
	}
	switch x := v.(type) {
	case []string:
		return append([]string(nil), x...)
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			s := strings.TrimSpace(fmt.Sprint(item))
			if s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return nil
		}
		if strings.HasPrefix(s, "[") {
			v, err := pyval.FromYAML([]byte(s))
			if err == nil {
				if arr, ok := v.([]any); ok {
					return stringList(arr)
				}
			}
		}
		return []string{s}
	default:
		s := strings.TrimSpace(fmt.Sprint(x))
		if s == "" {
			return nil
		}
		return []string{s}
	}
}

func stringSet(v any) map[string]bool {
	m := map[string]bool{}
	for _, s := range stringList(v) {
		if s = strings.TrimSpace(s); s != "" {
			m[s] = true
		}
	}
	return m
}
