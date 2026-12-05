package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	desktopRootEntry = "plugin.js"
	desktopDirName   = "desktop"
)

// RE2-safe forbidden rules (official plugin_validate_desktop._FORBIDDEN subset).
// Lookbehind/lookahead forms are adapted; dynamic-import allowlist is post-filtered in Go.
var desktopForbidden = []struct {
	rule string
	re   *regexp.Regexp
}{
	{"dynamic code evaluation", regexp.MustCompile(`(?:^|[^A-Za-z0-9_$.])eval\(|\bnew\s+Function\(`)},
	{"dynamic import outside the SDK", regexp.MustCompile(`\bimport\s*\(`)},
	{"remote import outside the SDK", regexp.MustCompile(`\bimport\s+(?:[^;'"\x60]*?\bfrom\s*)?['"][a-zA-Z][\w+.-]*:`)},
	{"script injection", regexp.MustCompile(`createElement\(\s*['"]script['"]\s*\)|<script\b`)},
	{"app DOM reach", regexp.MustCompile(`\bdocument\.(?:querySelector(?:All)?|getElementsBy\w+|getElementById)\(\s*[\x60'"][^'"\x60]*\[data-(?:slot|toast|sidebar|testid)\b`)},
	{"app DOM reach", regexp.MustCompile(`\.observe\(\s*document\.body\s*,\s*\{[^}]*\b(?:childList|subtree)\b`)},
	{"preview guest reach", regexp.MustCompile(`\b(?:querySelector(?:All)?|closest|getElementsByTagName|createElement)\(\s*[\x60'"]webview\b`)},
}

var desktopReview = []struct {
	cue string
	re  *regexp.Regexp
}{
	{"raw bridge window.hermesDesktop", regexp.MustCompile(`\b(?:window|globalThis|self)\s*(?:\?\.|\.)\s*hermesDesktop\b`)},
	{"app markup selector", regexp.MustCompile(`\[data-(?:slot|toast|sidebar|testid|tree-[\w-]+|pane-host|titlebar-cluster)\b`)},
}

var desktopImportAllowRE = regexp.MustCompile(`^\s*['"](?:@hermes/plugin-sdk|react)(?:/[\w/-]*)?['"]`)

// stripJSComments keeps string literals, blanks // and /* */ comments (newline-preserving).
// State machine replaces official _COMMENT lookbehind regex for RE2/portability.
func stripJSComments(source string) string {
	var b strings.Builder
	b.Grow(len(source))
	i := 0
	for i < len(source) {
		c := source[i]
		// string / template
		if c == '"' || c == '\'' || c == '`' {
			quote := c
			b.WriteByte(c)
			i++
			for i < len(source) {
				ch := source[i]
				b.WriteByte(ch)
				if ch == '\\' && i+1 < len(source) {
					b.WriteByte(source[i+1])
					i += 2
					continue
				}
				i++
				if ch == quote {
					break
				}
				if quote != '`' && ch == '\n' {
					break
				}
			}
			continue
		}
		// block comment
		if c == '/' && i+1 < len(source) && source[i+1] == '*' {
			i += 2
			for i+1 < len(source) {
				if source[i] == '*' && source[i+1] == '/' {
					i += 2
					break
				}
				if source[i] == '\n' {
					b.WriteByte('\n')
				}
				i++
			}
			continue
		}
		// line comment — skip protocol-like :// and word-prefixed //
		if c == '/' && i+1 < len(source) && source[i+1] == '/' {
			ok := true
			if i > 0 {
				prev, _ := utf8.DecodeLastRuneInString(source[:i])
				if prev == ':' || isJSIdentRune(prev) {
					ok = false
				}
			}
			if ok {
				i += 2
				for i < len(source) && source[i] != '\n' {
					i++
				}
				continue
			}
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

func isJSIdentRune(r rune) bool {
	return r == '_' || r == '$' || (r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')
}

func isDesktopSurface(rel string, rootEntry bool) bool {
	rel = filepath.ToSlash(rel)
	if !strings.HasSuffix(rel, ".js") {
		return false
	}
	parts := strings.Split(rel, "/")
	if len(parts) == 1 {
		return parts[0] == desktopRootEntry || rootEntry
	}
	return parts[0] == desktopDirName
}

func hasRootPluginJS(pluginDir string) bool {
	p := filepath.Join(pluginDir, desktopRootEntry)
	st, err := os.Lstat(p)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		return false
	}
	return underDir(pluginDir, p)
}

func desktopSurfaceFiles(pluginDir string) []string {
	rootEntry := hasRootPluginJS(pluginDir)
	var out []string
	// root *.js
	ents, err := os.ReadDir(pluginDir)
	if err == nil {
		for _, de := range ents {
			name := de.Name()
			if !strings.HasSuffix(name, ".js") {
				continue
			}
			info, err := de.Info()
			if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
				continue
			}
			abs := filepath.Join(pluginDir, name)
			if !underDir(pluginDir, abs) || !isDesktopSurface(name, rootEntry) {
				continue
			}
			out = append(out, abs)
		}
	}
	// desktop/**/*.js
	desk := filepath.Join(pluginDir, desktopDirName)
	st, err := os.Lstat(desk)
	if err == nil && st.Mode()&os.ModeSymlink == 0 && st.IsDir() {
		_ = filepath.WalkDir(desk, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".js") {
				return nil
			}
			info, err := d.Info()
			if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
				return nil
			}
			if !underDir(pluginDir, path) {
				return nil
			}
			rel, err := filepath.Rel(pluginDir, path)
			if err != nil || !isDesktopSurface(rel, rootEntry) {
				return nil
			}
			out = append(out, path)
			return nil
		})
	}
	sort.Strings(out)
	return out
}

type desktopHit struct {
	rule string
	rel  string
	line int
}

func lineOf(haystack string, offset int) int {
	if offset < 0 {
		return 1
	}
	if offset > len(haystack) {
		offset = len(haystack)
	}
	return strings.Count(haystack[:offset], "\n") + 1
}

func isAllowedDynamicImport(haystack string, matchEnd int) bool {
	rest := haystack[matchEnd:]
	return desktopImportAllowRE.MatchString(rest)
}

func desktopSurfaceFindings(source string) []desktopHit {
	stripped := stripJSComments(source)
	var hits []desktopHit
	for _, rule := range desktopForbidden {
		for _, loc := range rule.re.FindAllStringIndex(stripped, -1) {
			if rule.rule == "dynamic import outside the SDK" {
				if isAllowedDynamicImport(stripped, loc[1]) {
					continue
				}
			}
			hits = append(hits, desktopHit{rule: rule.rule, line: lineOf(stripped, loc[0])})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].line != hits[j].line {
			return hits[i].line < hits[j].line
		}
		return hits[i].rule < hits[j].rule
	})
	return hits
}

func desktopReviewFindings(source string) []desktopHit {
	stripped := stripJSComments(source)
	refused := map[int]bool{}
	for _, h := range desktopSurfaceFindings(source) {
		refused[h.line] = true
	}
	var hits []desktopHit
	seen := map[string]bool{}
	for _, cue := range desktopReview {
		for _, loc := range cue.re.FindAllStringIndex(stripped, -1) {
			line := lineOf(stripped, loc[0])
			if refused[line] {
				continue
			}
			key := fmt.Sprintf("%d|%s", line, cue.cue)
			if seen[key] {
				continue
			}
			seen[key] = true
			hits = append(hits, desktopHit{rule: cue.cue, line: line})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].line != hits[j].line {
			return hits[i].line < hits[j].line
		}
		return hits[i].rule < hits[j].rule
	})
	return hits
}

func formatDesktopHits(hits []desktopHit) string {
	n := len(hits)
	limit := 8
	parts := make([]string, 0, limit)
	for i, h := range hits {
		if i >= limit {
			break
		}
		parts = append(parts, fmt.Sprintf("%s (%s:%d)", h.rule, h.rel, h.line))
	}
	s := strings.Join(parts, "; ")
	if n > limit {
		s += fmt.Sprintf(" (+%d more)", n-limit)
	}
	return s
}

// checkDesktopSurface is official check_desktop_surface (RE2-safe pattern subset;
// regex-literal masking for markup rules leftover — may false-positive sanitizer regexes).
func checkDesktopSurface(report *ValidationReport, pluginDir string) {
	desk := filepath.Join(pluginDir, desktopDirName)
	hasDesk := false
	if st, err := os.Lstat(desk); err == nil && st.Mode()&os.ModeSymlink == 0 && st.IsDir() {
		hasDesk = true
	}
	if !hasDesk && !hasRootPluginJS(pluginDir) {
		return
	}
	files := desktopSurfaceFiles(pluginDir)
	var refuse []desktopHit
	var review []desktopHit
	for _, abs := range files {
		rel, err := filepath.Rel(pluginDir, abs)
		if err != nil {
			continue
		}
		rel = filepath.ToSlash(rel)
		data, err := os.ReadFile(abs)
		if err != nil {
			continue
		}
		src := string(data)
		// strip UTF-8 BOM
		src = strings.TrimPrefix(src, "\ufeff")
		for _, h := range desktopSurfaceFindings(src) {
			h.rel = rel
			refuse = append(refuse, h)
		}
		for _, h := range desktopReviewFindings(src) {
			h.rel = rel
			review = append(review, h)
		}
	}
	detail := "stays inside the plugin SDK surface"
	if len(refuse) > 0 {
		detail = formatDesktopHits(refuse)
	}
	report.add("desktop surface", len(refuse) == 0, detail)
	if len(review) > 0 {
		report.warn("desktop surface review (catalog rule 8: SDK surface only): " + formatDesktopHits(review) +
			". Use ctx.files / ctx.os / host.request and SDK slots, or open an issue for the hook you need.")
	}
}
