package tools

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
)

type span struct{ Start, End int } // rune offsets in the original content

var unicodeMap = map[rune]string{
	'\u201c': `"`, '\u201d': `"`,
	'\u2018': "'", '\u2019': "'",
	'\u2014': "--", '\u2013': "-",
	'\u2026': "...", '\u00a0': " ",
	'\u2212': "-",
	'\u2000': " ", '\u2001': " ", '\u2002': " ", '\u2003': " ",
	'\u2004': " ", '\u2005': " ", '\u2006': " ", '\u2007': " ",
	'\u2008': " ", '\u2009': " ", '\u200a': " ", '\u202f': " ",
	'\u205f': " ", '\u3000': " ",
}

func unicodeNormalize(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for _, ch := range text {
		if repl, ok := unicodeMap[ch]; ok {
			b.WriteString(repl)
		} else {
			b.WriteRune(ch)
		}
	}
	return b.String()
}

func splitLinesRunes(s string) []string {
	return strings.Split(s, "\n")
}

func calculateLinePositions(contentLines []string, startLine, endLine, contentLen int) span {
	startPos := 0
	for _, line := range contentLines[:startLine] {
		startPos += runeLen(line) + 1
	}
	endPos := 0
	for _, line := range contentLines[:endLine] {
		endPos += runeLen(line) + 1
	}
	endPos--
	if endPos > contentLen {
		endPos = contentLen
	}
	if endPos < startPos {
		endPos = startPos
	}
	return span{startPos, endPos}
}

func runeLen(s string) int { return len([]rune(s)) }

func windowSpans(content string, contentLines []string, n int, accept func(int) bool) []span {
	clen := runeLen(content)
	var out []span
	for i := 0; i <= len(contentLines)-n; i++ {
		if accept(i) {
			out = append(out, calculateLinePositions(contentLines, i, i+n, clen))
		}
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func matchTransformedLines(content, pattern string, transform func([]string) []string) []span {
	contentLines := splitLinesRunes(content)
	patternNorm := transform(splitLinesRunes(pattern))
	n := len(patternNorm)
	return windowSpans(content, contentLines, n, func(i int) bool {
		return equalStrings(transform(contentLines[i:i+n]), patternNorm)
	})
}

func stripBoundary(lines []string) []string {
	out := append([]string(nil), lines...)
	out[0] = strings.TrimSpace(out[0])
	if len(out) > 1 {
		out[len(out)-1] = strings.TrimSpace(out[len(out)-1])
	}
	return out
}

func buildOrigToNormMap(original string) []int {
	result := make([]int, 0, runeLen(original)+1)
	normPos := 0
	for _, ch := range original {
		result = append(result, normPos)
		if repl, ok := unicodeMap[ch]; ok {
			normPos += runeLen(repl)
		} else {
			normPos++
		}
	}
	result = append(result, normPos)
	return result
}

func invertNormMap(origToNorm []int) map[int]int {
	inverted := map[int]int{}
	for origPos, normPos := range origToNorm[:len(origToNorm)-1] {
		if _, ok := inverted[normPos]; !ok {
			inverted[normPos] = origPos
		}
	}
	return inverted
}

func normEndToOrig(origToNorm []int, origStart, normEnd int) int {
	origLen := len(origToNorm) - 1
	origEnd := origStart
	for origEnd < origLen && origToNorm[origEnd] < normEnd {
		origEnd++
	}
	return origEnd
}

func mapPositionsNormToOrig(origToNorm []int, normMatches []span) []span {
	normToOrigStart := invertNormMap(origToNorm)
	var results []span
	for _, m := range normMatches {
		if origStart, ok := normToOrigStart[m.Start]; ok {
			results = append(results, span{origStart, normEndToOrig(origToNorm, origStart, m.End)})
		}
	}
	return results
}

func mapNormalizedPositions(original, normalized string, normalizedMatches []span) []span {
	origRunes := []rune(original)
	normRunes := []rune(normalized)
	origToNorm := make([]int, 0, len(origRunes))
	origIdx, normIdx := 0, 0
	for origIdx < len(origRunes) && normIdx < len(normRunes) {
		if origRunes[origIdx] == normRunes[normIdx] {
			origToNorm = append(origToNorm, normIdx)
			origIdx++
			normIdx++
		} else if (origRunes[origIdx] == ' ' || origRunes[origIdx] == '\t') && normRunes[normIdx] == ' ' {
			origToNorm = append(origToNorm, normIdx)
			origIdx++
			if origIdx < len(origRunes) && origRunes[origIdx] != ' ' && origRunes[origIdx] != '\t' {
				normIdx++
			}
		} else {
			origToNorm = append(origToNorm, normIdx)
			origIdx++
		}
	}
	for origIdx < len(origRunes) {
		origToNorm = append(origToNorm, len(normRunes))
		origIdx++
	}
	normToOrigStart := map[int]int{}
	normToOrigEnd := map[int]int{}
	for origPos, normPos := range origToNorm {
		if _, ok := normToOrigStart[normPos]; !ok {
			normToOrigStart[normPos] = origPos
		}
		normToOrigEnd[normPos] = origPos
	}
	var originalMatches []span
	for _, m := range normalizedMatches {
		var origStart int
		if s, ok := normToOrigStart[m.Start]; ok {
			origStart = s
		} else {
			origStart = len(origToNorm)
			for i, n := range origToNorm {
				if n >= m.Start {
					origStart = i
					break
				}
			}
		}
		var origEnd int
		if e, ok := normToOrigEnd[m.End-1]; ok {
			origEnd = e + 1
		} else {
			origEnd = origStart + (m.End - m.Start)
		}
		if m.End < len(normRunes) && m.End > 0 && normRunes[m.End-1] == ' ' {
			for origEnd < len(origRunes) && (origRunes[origEnd] == ' ' || origRunes[origEnd] == '\t') {
				origEnd++
			}
		}
		if origEnd > len(origRunes) {
			origEnd = len(origRunes)
		}
		originalMatches = append(originalMatches, span{origStart, origEnd})
	}
	return originalMatches
}

func strategyExact(content, pattern string) []span {
	if pattern == "" {
		return nil
	}
	cr, pr := []rune(content), []rune(pattern)
	var out []span
	for i := 0; i <= len(cr)-len(pr); {
		if runeSliceEqual(cr[i:i+len(pr)], pr) {
			out = append(out, span{i, i + len(pr)})
			i += len(pr)
		} else {
			i++
		}
	}
	return out
}

func runeSliceEqual(a, b []rune) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func strategyLineTrimmed(content, pattern string) []span {
	return matchTransformedLines(content, pattern, func(ls []string) []string {
		out := make([]string, len(ls))
		for i, l := range ls {
			out[i] = strings.TrimSpace(l)
		}
		return out
	})
}

var spaceTabRun = regexp.MustCompile(`[ \t]+`)

func strategyWhitespaceNormalized(content, pattern string) []span {
	normalize := func(s string) string { return spaceTabRun.ReplaceAllString(s, " ") }
	contentN := normalize(content)
	matches := strategyExact(contentN, normalize(pattern))
	if len(matches) == 0 {
		return nil
	}
	return mapNormalizedPositions(content, contentN, matches)
}

// pythonWS is official regex \s (Unicode).
func pythonIsWS(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\r', '\f', '\v', '\u0085', '\u00a0', '\u1680',
		'\u2028', '\u2029', '\u202f', '\u205f', '\u3000':
		return true
	}
	if r >= '\u2000' && r <= '\u200a' {
		return true
	}
	return unicode.Is(unicode.Zs, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r)
}

func collapseWSToSpace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inRun := false
	for _, r := range s {
		if pythonIsWS(r) {
			if !inRun {
				b.WriteByte(' ')
				inRun = true
			}
			continue
		}
		inRun = false
		b.WriteRune(r)
	}
	return b.String()
}

func strategyWhitespaceCollapsed(content, pattern string) []span {
	if pattern != strings.TrimSpace(pattern) {
		return nil
	}
	matches := strategyExact(collapseWSToSpace(content), collapseWSToSpace(pattern))
	if len(matches) == 0 {
		return nil
	}
	cr := []rune(content)
	var runStarts []int
	shrunk := []int{0}
	i := 0
	for i < len(cr) {
		if !pythonIsWS(cr[i]) {
			i++
			continue
		}
		j := i
		for j < len(cr) && pythonIsWS(cr[j]) {
			j++
		}
		if j-i >= 2 {
			runStarts = append(runStarts, i-shrunk[len(shrunk)-1])
			shrunk = append(shrunk, shrunk[len(shrunk)-1]+(j-i)-1)
		}
		i = j
	}
	toOriginal := func(normPos int) int {
		// bisect_left(run_starts, norm_pos)
		idx := sort.Search(len(runStarts), func(k int) bool { return runStarts[k] >= normPos })
		return normPos + shrunk[idx]
	}
	out := make([]span, len(matches))
	for i, m := range matches {
		out[i] = span{toOriginal(m.Start), toOriginal(m.End)}
	}
	return out
}

func strategyIndentationFlexible(content, pattern string) []span {
	return matchTransformedLines(content, pattern, func(ls []string) []string {
		out := make([]string, len(ls))
		for i, l := range ls {
			out[i] = strings.TrimLeft(l, " \t")
		}
		return out
	})
}

func strategyEscapeNormalized(content, pattern string) []span {
	unesc := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(pattern, `\n`, "\n"), `\t`, "\t"), `\r`, "\r")
	if unesc == pattern {
		return nil
	}
	return strategyExact(content, unesc)
}

func strategyTrimmedBoundary(content, pattern string) []span {
	return matchTransformedLines(content, pattern, stripBoundary)
}

func strategyUnicodeNormalized(content, pattern string) []span {
	normPattern := unicodeNormalize(pattern)
	normContent := unicodeNormalize(content)
	if normContent == content && normPattern == pattern {
		return nil
	}
	normMatches := strategyExact(normContent, normPattern)
	if len(normMatches) == 0 {
		normMatches = strategyLineTrimmed(normContent, normPattern)
	}
	if len(normMatches) == 0 {
		return nil
	}
	return mapPositionsNormToOrig(buildOrigToNormMap(content), normMatches)
}

func strategyBlockAnchor(content, pattern string) []span {
	patternLines := splitLinesRunes(unicodeNormalize(pattern))
	if len(patternLines) < 2 {
		return nil
	}
	firstLine := strings.TrimSpace(patternLines[0])
	lastLine := strings.TrimSpace(patternLines[len(patternLines)-1])
	n := len(patternLines)
	normContentLines := splitLinesRunes(unicodeNormalize(content))
	potential := map[int]struct{}{}
	for i := 0; i <= len(normContentLines)-n; i++ {
		if strings.TrimSpace(normContentLines[i]) == firstLine && strings.TrimSpace(normContentLines[i+n-1]) == lastLine {
			potential[i] = struct{}{}
		}
	}
	threshold := 0.70
	if len(potential) == 1 {
		threshold = 0.50
	}
	patternMiddle := strings.Join(patternLines[1:n-1], "\n")
	return windowSpans(content, splitLinesRunes(content), n, func(i int) bool {
		if _, ok := potential[i]; !ok {
			return false
		}
		if n <= 2 {
			return true
		}
		contentMiddle := strings.Join(normContentLines[i+1:i+n-1], "\n")
		return difflibRatio(contentMiddle, patternMiddle) >= threshold
	})
}

func strategyContextAware(content, pattern string) []span {
	patternLines := splitLinesRunes(pattern)
	contentLines := splitLinesRunes(content)
	n := len(patternLines)
	if n > len(contentLines) {
		return nil
	}
	firstPat := strings.TrimSpace(patternLines[0])
	lastPat := strings.TrimSpace(patternLines[len(patternLines)-1])
	sim := func(a, b string) float64 {
		if a == b {
			return 1
		}
		return difflibRatio(a, b)
	}
	return windowSpans(content, contentLines, n, func(i int) bool {
		block := contentLines[i : i+n]
		if sim(firstPat, strings.TrimSpace(block[0])) < 0.80 {
			return false
		}
		if sim(lastPat, strings.TrimSpace(block[n-1])) < 0.80 {
			return false
		}
		for k := 0; k < n; k++ {
			p := patternLines[k]
			if strings.TrimSpace(p) == "" {
				continue
			}
			if sim(strings.TrimSpace(p), strings.TrimSpace(block[k])) < 0.80 {
				return false
			}
		}
		return true
	})
}

type strategyFn func(content, pattern string) []span

type strategyEntry struct {
	name string
	fn   strategyFn
}

// Official STRATEGIES order (schema still says "9 strategies"; whitespace_collapsed
// is in the official chain as well).
var allStrategies = []strategyEntry{
	{"exact", strategyExact},
	{"line_trimmed", strategyLineTrimmed},
	{"whitespace_normalized", strategyWhitespaceNormalized},
	{"indentation_flexible", strategyIndentationFlexible},
	{"escape_normalized", strategyEscapeNormalized},
	{"trimmed_boundary", strategyTrimmedBoundary},
	{"unicode_normalized", strategyUnicodeNormalized},
	{"whitespace_collapsed", strategyWhitespaceCollapsed},
	{"block_anchor", strategyBlockAnchor},
	{"context_aware", strategyContextAware},
}

var similarityStrategies = map[string]bool{"block_anchor": true, "context_aware": true}

func preciseStrategies() []strategyEntry {
	var out []strategyEntry
	for _, e := range allStrategies {
		if !similarityStrategies[e.name] {
			out = append(out, e)
		}
	}
	return out
}

func similarityTier() []strategyEntry {
	var out []strategyEntry
	for _, e := range allStrategies {
		if similarityStrategies[e.name] {
			out = append(out, e)
		}
	}
	return out
}

func wholeLineStrategies() []strategyEntry {
	var out []strategyEntry
	for _, e := range allStrategies {
		if e.name == "line_trimmed" {
			out = append(out, e)
		}
	}
	return out
}
