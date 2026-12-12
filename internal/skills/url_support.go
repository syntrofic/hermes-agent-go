package skills

import (
	"net/url"
	"regexp"
	"sort"
	"strings"
)

var (
	supportPathPattern = regexp.MustCompile(`(?m)(?:\]\(|\x60|(?:^|[\s"']))((?:references|templates|scripts|assets|examples)/[^\s)\x60"'<>]+)`)
	supportTraversal   = regexp.MustCompile(`(?:references|templates|scripts|assets|examples)/(?:[^\s)\x60"'<>]*/)?\.\.(?:/|$)`)
	supportFlag        = regexp.MustCompile(`^(?:[A-Za-z0-9_~-]|%[0-9A-Fa-f]{2})+$`)
	supportSibling     = regexp.MustCompile(`\]\(([^)\s"'<>]+)`)
	supportFilename    = regexp.MustCompile(`^(?:\./)?[A-Za-z0-9][A-Za-z0-9._-]*$`)
	supportEndsAlnum   = regexp.MustCompile(`[A-Za-z0-9]$`)
)

func concreteSkillQuery(query string) bool {
	if query == "" {
		return true
	}
	for _, part := range strings.Split(query, "&") {
		key, _, hasValue := strings.Cut(part, "=")
		if !(hasValue && key != "") && !supportFlag.MatchString(part) {
			return false
		}
	}
	return true
}

// skillSupportPaths resolves local support-directory and same-directory links.
// An escaping support path invalidates the bundle, while a prose link to a
// document elsewhere in the repository is ignored.
func skillSupportPaths(text string) ([]string, bool) {
	normalized := strings.ReplaceAll(text, "\\", "/")
	if supportTraversal.MatchString(normalized) {
		return nil, false
	}
	paths := map[string]bool{}
	for _, m := range supportPathPattern.FindAllStringSubmatch(normalized, -1) {
		candidate := strings.TrimRight(m[1], ".,;:")
		u, err := url.Parse(candidate)
		if err != nil {
			return nil, false
		}
		if strings.HasSuffix(candidate, "?") || strings.ContainsAny(u.Path, "*?[]") || !concreteSkillQuery(u.RawQuery) {
			continue
		}
		path, err := NormalizeBundlePath(u.Path, "bundle file path", true)
		if err != nil || strings.IndexByte(path, 0) >= 0 {
			return nil, false
		}
		prefix, _, ok := strings.Cut(path, "/")
		if !ok || strings.ContainsAny(path, "*?<>") || !supportEndsAlnum.MatchString(path) {
			continue
		}
		switch prefix {
		case "references", "templates", "scripts", "assets", "examples":
			paths[path] = true
		}
	}
	for _, m := range supportSibling.FindAllStringSubmatch(normalized, -1) {
		raw := strings.TrimRight(m[1], ".,;:")
		u, err := url.Parse(raw)
		if err != nil || u.IsAbs() || strings.HasPrefix(raw, "/") {
			continue
		}
		name := strings.TrimPrefix(u.Path, "./")
		if strings.HasPrefix(name, "..") || strings.Contains(name, "/") || strings.EqualFold(name, "skill.md") ||
			!strings.Contains(strings.TrimLeft(name, "."), ".") || !supportFilename.MatchString(name) {
			continue
		}
		safe, err := NormalizeBundlePath(name, "bundle file path", true)
		if err != nil {
			return nil, false
		}
		paths[safe] = true
	}
	var out []string
	for name := range paths {
		out = append(out, name)
	}
	sort.Strings(out)
	return out, true
}
