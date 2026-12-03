package tools

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

const identicalStringsError = "No edit was applied because old_string and new_string are identical. " +
	"Provide the existing text to replace in old_string and the changed " +
	"replacement text in new_string."

const emptyOldStringError = "old_string is empty — nothing to match. Set old_string to the exact " +
	"existing text the replacement should replace (read the file first if " +
	"unsure). To create a new file or fully rewrite one, use write_file " +
	"instead. Do not re-send this call unchanged."

const whitespaceOldStringError = "old_string is only whitespace — provide non-blank text to match. Set it " +
	"to the exact existing text the replacement should replace (read the file " +
	"first if unsure). Do not re-send this call unchanged."

const gutterStrippedNote = "old_string carried read_file's line-number prefixes (`N|`); they were stripped " +
	"before matching. Send file text without the `N|` gutter next time."

const gutterNewStringError = "old_string looks like read_file output with its `N|` line-number prefixes, but " +
	"new_string's `N|` prefixes are not a clean read_file gutter (missing on some non-blank " +
	"lines, or not numbered consecutively), so the intended replacement text is ambiguous. " +
	"Resend both strings without any `N|` prefixes."

const gutterMissSuffix = " (its read_file `N|` line-number prefixes were stripped first; only an exact or " +
	"whitespace-tolerant match of the remaining text is accepted)"

var gutterLineRe = regexp.MustCompile(`(?m)^(\d+)\|`)

// fuzzyResult is official (new_content, match_count, strategy_name, error).
type fuzzyResult struct {
	Content    string
	Count      int
	Strategy   string
	Error      string
	Correction string
}

func fuzzyFindAndReplace(content, oldString, newString string, replaceAll bool) fuzzyResult {
	res, _ := fuzzyFindAndReplaceNotes(content, oldString, newString, replaceAll)
	return res
}

func fuzzyFindAndReplaceNotes(content, oldString, newString string, replaceAll bool) (fuzzyResult, []string) {
	var notes []string
	if oldString == "" {
		return fuzzyResult{Content: content, Error: emptyOldStringError}, notes
	}
	if strings.TrimSpace(oldString) == "" {
		return fuzzyResult{Content: content, Error: whitespaceOldStringError}, notes
	}
	correctedOld, correctedNew, correctionNote, err := maybeCorrectEscapeDrift(oldString, newString, content)
	if err != nil {
		return fuzzyResult{Content: content, Error: err.Error()}, notes
	}
	oldString, newString = correctedOld, correctedNew
	if oldString == newString {
		return fuzzyResult{Content: content, Error: identicalStringsError}, notes
	}
	result, ok := runStrategyChain(content, oldString, newString, replaceAll, preciseStrategies())
	strippedOld, strippedStrats, hasGutter := gutterStrippedOld(content, oldString)
	if !ok && hasGutter {
		result, ok = gutterRecovery(content, strippedOld, strippedStrats, newString, replaceAll, &notes)
	} else if !ok {
		result, ok = runStrategyChain(content, oldString, newString, replaceAll, similarityTier())
	}
	if !ok {
		err := "Could not find a match for old_string in the file"
		if hasGutter {
			err += gutterMissSuffix
		}
		return fuzzyResult{Content: content, Error: err}, notes
	}
	if result.Error == "" && correctionNote != "" {
		notes = append(notes, correctionNote)
		result.Correction = correctionNote
	}
	return result, notes
}

func runStrategyChain(content, oldString, newString string, replaceAll bool, strategies []strategyEntry) (fuzzyResult, bool) {
	for _, st := range strategies {
		matches := st.fn(content, oldString)
		if len(matches) == 0 {
			continue
		}
		if len(matches) > 1 && !replaceAll {
			locs := formatMatchLocationsSpans(content, matches)
			return fuzzyResult{Content: content, Error: fmt.Sprintf(
				"Found %d matches for old_string. Provide more context to make it unique, or use replace_all=True. Matches:\n%s",
				len(matches), locs)}, true
		}
		if replaceAll && len(matches) > 1 && similarityStrategies[st.name] {
			return fuzzyResult{Content: content, Error: fmt.Sprintf(
				"Found %d approximate matches via the '%s' strategy; replace_all only applies to exact matches. Provide the precise text (whitespace included) so an exact/line-trimmed match can be made.",
				len(matches), st.name)}, true
		}
		if st.name != "exact" {
			if drift := detectEscapeDrift(content, matches, oldString, newString); drift != "" {
				return fuzzyResult{Content: content, Error: drift}, true
			}
		}
		effectiveNew := maybeUnescapeNewString(newString, content, matches, oldString)
		var oldForIndent string
		if st.name != "exact" {
			oldForIndent = oldString
		}
		var plan *unicodePlan
		if st.name == "unicode_normalized" {
			p := unicodeEditPlan(oldString, effectiveNew)
			plan = &p
		}
		newContent := applyReplacements(content, matches, effectiveNew, oldForIndent, plan)
		return fuzzyResult{Content: newContent, Count: len(matches), Strategy: st.name}, true
	}
	return fuzzyResult{}, false
}

func stripLineNumberGutter(text string, minNumbered int) (string, bool) {
	var stripped []string
	var expected *int
	numbered := 0
	for _, line := range strings.Split(text, "\n") {
		m := regexp.MustCompile(`^(\d+)\|`).FindStringSubmatch(line)
		if m == nil && strings.TrimSpace(line) != "" {
			return "", false
		}
		if m != nil {
			n := 0
			fmt.Sscanf(m[1], "%d", &n)
			if expected != nil && n != *expected {
				return "", false
			}
			expected = &n
			numbered++
			line = line[len(m[0]):]
		}
		if expected != nil {
			v := *expected + 1
			expected = &v
		}
		stripped = append(stripped, line)
	}
	if numbered < minNumbered {
		return "", false
	}
	return strings.Join(stripped, "\n"), true
}

func gutterStrippedOld(content, oldString string) (string, []strategyEntry, bool) {
	stripped, ok := stripLineNumberGutter(oldString, 1)
	if !ok || strings.TrimSpace(stripped) == "" || gutterLineRe.MatchString(content) {
		return "", nil, false
	}
	if _, multi := stripLineNumberGutter(oldString, 2); !multi {
		return stripped, wholeLineStrategies(), true
	}
	return stripped, preciseStrategies(), true
}

func gutterRecovery(content, strippedOld string, strategies []strategyEntry, newString string, replaceAll bool, notes *[]string) (fuzzyResult, bool) {
	strippedNew, ok := stripLineNumberGutter(newString, 1)
	if !ok {
		if gutterLineRe.MatchString(newString) {
			return fuzzyResult{Content: content, Error: gutterNewStringError}, true
		}
		strippedNew = newString
	}
	if strippedOld == strippedNew {
		return fuzzyResult{Content: content, Error: identicalStringsError}, true
	}
	result, found := runStrategyChain(content, strippedOld, strippedNew, replaceAll, strategies)
	if found && result.Error == "" && notes != nil {
		*notes = append(*notes, gutterStrippedNote)
	}
	return result, found
}

func isAlreadyApplied(content, oldS, newS string) bool {
	if newS == "" || len(strings.TrimSpace(newS)) < 8 || !strings.Contains(content, newS) {
		return false
	}
	return oldS == newS || !strings.Contains(content, oldS)
}

func matchedRegions(content string, matches []span) string {
	cr := []rune(content)
	var b strings.Builder
	for _, m := range matches {
		b.WriteString(string(cr[m.Start:m.End]))
	}
	return b.String()
}

func formatMatchLocationsSpans(content string, matches []span) string {
	capN := 5
	cr := []rune(content)
	var rows []string
	for i, m := range matches {
		if i >= capN {
			break
		}
		lineNo := strings.Count(string(cr[:m.Start]), "\n") + 1
		lineStart := strings.LastIndex(string(cr[:m.Start]), "\n") + 1
		// lineStart is byte offset in prefix string which equals rune start mapped to bytes of prefix...
		// Safer: work in runes
		ls := 0
		for j := m.Start - 1; j >= 0; j-- {
			if cr[j] == '\n' {
				ls = j + 1
				break
			}
		}
		le := len(cr)
		for j := ls; j < len(cr); j++ {
			if cr[j] == '\n' {
				le = j
				break
			}
		}
		snippet := strings.TrimSpace(string(cr[ls:le]))
		if len([]rune(snippet)) > 80 {
			snippet = string([]rune(snippet)[:77]) + "..."
		}
		rows = append(rows, fmt.Sprintf("  L%d: %s", lineNo, snippet))
		_ = lineStart
	}
	if extra := len(matches) - capN; extra > 0 {
		rows = append(rows, fmt.Sprintf("  ... and %d more", extra))
	}
	return strings.Join(rows, "\n")
}

func detectNewlineLiteralDrift(content string, matches []span, oldString, newString string) string {
	if !strings.Contains(newString, `\n`) {
		return ""
	}
	oldLiterals := strings.Count(oldString, `\n`)
	cr := []rune(content)
	for _, m := range matches {
		region := string(cr[m.Start:m.End])
		if strings.Contains(region, "\n") && oldLiterals > strings.Count(region, `\n`) {
			return "Escape-drift detected: old_string contains more literal " +
				`'\\n' sequences than the matched region of the file, which ` +
				"has real line breaks there instead. This is almost always a " +
				"tool-call serialization artifact where a line break got escaped " +
				"one extra time; new_string would write it as backslash + n. " +
				"Re-read the file with read_file and pass old_string/new_string " +
				"with actual line breaks, keeping only the '\\\\n' sequences " +
				"that appear literally in the file."
		}
	}
	return ""
}

func detectEscapeDrift(content string, matches []span, oldString, newString string) string {
	hasQuote := strings.Contains(newString, `\'`) || strings.Contains(newString, `\"`)
	if !hasQuote && !strings.Contains(oldString, `\`) {
		return ""
	}
	regions := matchedRegions(content, matches)
	if hasQuote {
		for _, suspect := range []string{`\'`, `\"`} {
			if strings.Contains(newString, suspect) && strings.Contains(oldString, suspect) && !strings.Contains(regions, suspect) {
				plain := string(suspect[1])
				return "Escape-drift detected: old_string and new_string contain " +
					"the literal sequence " + pyRepr(suspect) + " but the matched region of " +
					"the file does not. This is almost always a tool-call " +
					"serialization artifact where an apostrophe or quote got " +
					"prefixed with a spurious backslash. Re-read the file with " +
					"read_file and pass old_string/new_string without " +
					"backslash-escaping " + pyRepr(plain) + " characters."
			}
		}
	}
	if d := detectNewlineLiteralDrift(content, matches, oldString, newString); d != "" {
		return d
	}
	return detectBackslashDoubling(regions, oldString, newString)
}

func pyRepr(s string) string {
	// Official uses Python !r: single quotes, escape as needed.
	r := strings.ReplaceAll(s, `\`, `\\`)
	r = strings.ReplaceAll(r, `'`, `\'`)
	return "'" + r + "'"
}

func backslashRuns(s string) []int {
	var out []int
	for _, run := range backslashRunRe.FindAllString(s, -1) {
		out = append(out, len(run))
	}
	return out
}

func detectBackslashDoubling(matchedRegions, oldString, newString string) string {
	oldRuns := backslashRuns(oldString)
	fileRuns := backslashRuns(matchedRegions)
	if len(oldRuns) == 0 || len(fileRuns) == 0 || len(oldRuns) != len(fileRuns) {
		return ""
	}
	same := true
	double := true
	anyLong := false
	for i := range oldRuns {
		if oldRuns[i] != fileRuns[i] {
			same = false
		}
		if oldRuns[i] != fileRuns[i]*2 {
			double = false
		}
		if fileRuns[i] >= 2 {
			anyLong = true
		}
	}
	if same || !double {
		return ""
	}
	if !(anyLong || len(fileRuns) >= 2) {
		return ""
	}
	newRuns := backslashRuns(newString)
	if len(newRuns) == len(fileRuns) {
		eq := true
		for i := range newRuns {
			if newRuns[i] != fileRuns[i] {
				eq = false
				break
			}
		}
		if eq {
			return ""
		}
	}
	return "Escape-drift detected: every backslash run in old_string is exactly " +
		"twice as long as in the matched region of the file (e.g. the file " +
		"has `\\\\` where old_string has `\\\\\\\\`). The tool-call arguments " +
		"were JSON-escaped one extra time; applying new_string verbatim would " +
		"double every backslash in the file. Re-read the file with read_file " +
		"and resend old_string/new_string with the backslash counts exactly " +
		"as they appear in the file."
}

func hasCRNotInCRLF(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '\r' && (i+1 >= len(s) || s[i+1] != '\n') {
			return true
		}
	}
	return false
}

func maybeUnescapeNewString(newString, content string, matches []span, oldString string) string {
	if !strings.Contains(newString, `\t`) && !strings.Contains(newString, `\r`) {
		return newString
	}
	regions := matchedRegions(content, matches)
	type pair struct {
		literal, control string
		typedInOld       bool
	}
	pairs := []pair{
		{`\t`, "\t", strings.Contains(oldString, "\t")},
		{`\r`, "\r", hasCRNotInCRLF(oldString)},
	}
	for _, p := range pairs {
		if strings.Contains(newString, p.literal) && strings.Contains(regions, p.control) &&
			(strings.Contains(oldString, p.literal) || p.typedInOld) {
			newString = strings.ReplaceAll(newString, p.literal, p.control)
		}
	}
	return newString
}

func leadingWhitespace(line string) string {
	return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
}

func firstMeaningfulLine(text string) (string, bool) {
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			return line, true
		}
	}
	return "", false
}

func matchStartsMidLine(content string, start, end int) bool {
	cr := []rune(content)
	firstLineStart := start
	for _, line := range strings.Split(string(cr[start:end]), "\n") {
		if strings.TrimSpace(line) != "" {
			lineStart := 0
			for j := firstLineStart - 1; j >= 0; j-- {
				if cr[j] == '\n' {
					lineStart = j + 1
					break
				}
			}
			prefix := strings.Trim(string(cr[lineStart:firstLineStart]), " \t\r")
			return prefix != ""
		}
		firstLineStart += runeLen(line) + 1
	}
	return false
}

func reindentReplacement(fileRegion, oldString, newString string, midLine bool) string {
	if newString == "" || midLine {
		return newString
	}
	oldFirst, ok1 := firstMeaningfulLine(oldString)
	fileFirst, ok2 := firstMeaningfulLine(fileRegion)
	if !ok1 || !ok2 {
		return newString
	}
	oldIndent := leadingWhitespace(oldFirst)
	fileIndent := leadingWhitespace(fileFirst)
	if oldIndent == fileIndent {
		return newString
	}
	var out []string
	for _, line := range strings.Split(newString, "\n") {
		if strings.TrimSpace(line) == "" {
			out = append(out, line)
		} else if strings.HasPrefix(leadingWhitespace(line), oldIndent) {
			out = append(out, fileIndent+line[len(oldIndent):])
		} else {
			out = append(out, fileIndent+strings.TrimLeft(line, " \t"))
		}
	}
	return strings.Join(out, "\n")
}

type unicodePlan struct {
	normOld string
	ops     []opcode
}

func unicodeEditPlan(oldString, newString string) unicodePlan {
	normOld := unicodeNormalize(oldString)
	return unicodePlan{normOld: normOld, ops: newSeqMatcherStr(normOld, newString).opcodes()}
}

func preserveUnicodeInReplacement(fileRegion, newString string, plan unicodePlan) string {
	if plan.normOld != unicodeNormalize(fileRegion) {
		return newString
	}
	fileOrigToNorm := buildOrigToNormMap(fileRegion)
	fr := []rune(fileRegion)
	nr := []rune(newString)
	var parts []rune
	for _, op := range plan.ops {
		switch op.tag {
		case "equal":
			origStart := sort.Search(len(fileOrigToNorm), func(i int) bool { return fileOrigToNorm[i] > op.i1 }) - 1
			if origStart < 0 {
				origStart = 0
			}
			origEnd := normEndToOrig(fileOrigToNorm, origStart, op.i2)
			parts = append(parts, fr[origStart:origEnd]...)
		case "delete":
		default:
			parts = append(parts, nr[op.j1:op.j2]...)
		}
	}
	return string(parts)
}

func applyReplacements(content string, matches []span, newString, oldString string, plan *unicodePlan) string {
	cr := []rune(content)
	sorted := append([]span(nil), matches...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Start > sorted[j].Start })
	for _, m := range sorted {
		adjusted := newString
		if oldString != "" {
			region := string(cr[m.Start:m.End])
			if plan != nil {
				adjusted = preserveUnicodeInReplacement(region, adjusted, *plan)
			}
			adjusted = reindentReplacement(region, oldString, adjusted, matchStartsMidLine(content, m.Start, m.End))
		}
		adj := []rune(adjusted)
		cr = append(cr[:m.Start], append(adj, cr[m.End:]...)...)
	}
	return string(cr)
}

func visualizeWhitespace(line string) string {
	stripped := strings.TrimLeft(line, " \t")
	prefix := line[:len(line)-len(stripped)]
	prefix = strings.ReplaceAll(strings.ReplaceAll(prefix, "\t", "→"), " ", "·")
	return prefix + stripped
}

func findClosestLines(oldString, content string, contextLines, maxResults int) string {
	if contextLines <= 0 {
		contextLines = 2
	}
	if maxResults <= 0 {
		maxResults = 3
	}
	oldLines := strings.Split(oldString, "\n")
	contentLines := strings.Split(content, "\n")
	if len(oldLines) == 0 || len(contentLines) == 0 {
		return ""
	}
	anchor := strings.TrimSpace(oldLines[0])
	if anchor == "" {
		for _, l := range oldLines {
			if strings.TrimSpace(l) != "" {
				anchor = strings.TrimSpace(l)
				break
			}
		}
	}
	if anchor == "" {
		return ""
	}
	type scored struct {
		ratio float64
		idx   int
	}
	var scoredL []scored
	for i, line := range contentLines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		scoredL = append(scoredL, scored{difflibRatio(anchor, strings.TrimSpace(line)), i})
	}
	sort.SliceStable(scoredL, func(i, j int) bool { return scoredL[i].ratio > scoredL[j].ratio })
	var top []scored
	for _, s := range scoredL {
		if s.ratio > 0.3 {
			top = append(top, s)
		}
		if len(top) >= maxResults {
			break
		}
	}
	if len(top) == 0 {
		return ""
	}
	var parts []string
	seen := map[[2]int]bool{}
	for _, s := range top {
		start := s.idx - contextLines
		if start < 0 {
			start = 0
		}
		end := s.idx + len(oldLines) + contextLines
		if end > len(contentLines) {
			end = len(contentLines)
		}
		key := [2]int{start, end}
		if seen[key] {
			continue
		}
		seen[key] = true
		var chunk []string
		for j := 0; j < end-start; j++ {
			chunk = append(chunk, fmt.Sprintf("%4d| %s", start+j+1, contentLines[start+j]))
		}
		parts = append(parts, strings.Join(chunk, "\n"))
	}
	result := strings.Join(parts, "\n---\n")
	bestLine := contentLines[top[0].idx]
	if strings.TrimSpace(bestLine) == anchor && bestLine != oldLines[0] {
		result += "\n\nWhitespace difference detected (→ = tab, · = space):\n" +
			"  file has: " + visualizeWhitespace(bestLine) + "\n" +
			"  you sent: " + visualizeWhitespace(oldLines[0]) + "\n" +
			"Use the exact whitespace shown in 'file has'."
	}
	return result
}

func formatNoMatchHint(errorText string, matchCount int, oldString, content string) string {
	if matchCount != 0 || errorText == "" || !strings.HasPrefix(errorText, "Could not find") {
		return ""
	}
	hint := findClosestLines(oldString, content, 2, 3)
	if hint == "" {
		return ""
	}
	return "\n\nDid you mean one of these sections?\n" + hint
}

func boundaryNote(strategies []string) string {
	var used []string
	seen := map[string]bool{}
	for _, s := range strategies {
		if similarityStrategies[s] && !seen[s] {
			used = append(used, s)
			seen[s] = true
		}
	}
	if len(used) == 0 {
		return ""
	}
	return "Non-exact match (strategy: " + strings.Join(used, ", ") + "). The edit span was located " +
		"approximately, not matched to old_string's literal boundaries — review the diff below to " +
		"confirm the change landed exactly where intended (a shifted boundary can duplicate or " +
		"drop a line just outside the edited region)."
}
