package redact

import (
	"sort"
	"strings"
)

// ---- agent/redact_control_split.py --------------------------------------------

var (
	reControlChars = pat(mCT, "_CONTROL_CHARS_RE")
	reCSISeq       = pat(mCT, "_CSI_SEQ_RE")
	tokenBodyChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-.+/"
	reTabBreak     = MustCompile(`[\t\n\r]`, 0)
)

func stripShadow(text []rune) ([]rune, []bool, []int) {
	var shadow []rune
	noise := make([]bool, len(text))
	var origIdx []int
	i := 0
	for i < len(text) {
		c := text[i]
		if c == 0x1b || c == 0x9b {
			if csi := reCSISeq.MatchAt(text, i); csi != nil {
				for k := i; k < csi.End(); k++ {
					noise[k] = true
				}
				i = csi.End()
				continue
			}
		}
		if reControlChars.FullMatch(string(c)) != nil {
			noise[i] = true
		} else {
			shadow = append(shadow, c)
			origIdx = append(origIdx, i)
		}
		i++
	}
	return shadow, noise, origIdx
}

type span struct {
	start, end int
	plain      bool
}

func iterWithSwallowed(re *Re, text []rune) []*M {
	var out []*M
	s := string(text)
	for _, m := range re.FindAll(s) {
		out = append(out, m)
		pos := m.GStart(1) + 1
		for {
			inner := re.SearchFrom(text, pos)
			if inner == nil || inner.GStart(1) >= m.GEnd(1) {
				break
			}
			if inner.GEnd(1) > m.GEnd(1) {
				out = append(out, inner)
				break
			}
			pos = inner.GEnd(1)
		}
	}
	return out
}

func union(spans []span) []span {
	sort.SliceStable(spans, func(i, j int) bool {
		a, b := spans[i], spans[j]
		if a.start != b.start {
			return a.start < b.start
		}
		if a.end != b.end {
			return a.end < b.end
		}
		return !a.plain && b.plain
	})
	var merged []span
	for _, s := range spans {
		if len(merged) > 0 && s.start < merged[len(merged)-1].end {
			l := &merged[len(merged)-1]
			if s.end > l.end {
				l.end = s.end
			}
			l.plain = l.plain && s.plain
		} else {
			merged = append(merged, s)
		}
	}
	return merged
}

type skipFn func(m *M, field string) bool

func candidateSpans(text, shadow []rune, noise []bool, origIdx []int, re, prefixRe *Re, skip skipFn) []span {
	var out []span
	for _, m := range iterWithSwallowed(re, shadow) {
		body, bodyStart := []rune(m.G(1)), m.GStart(1)
		start := origIdx[bodyStart]
		end := origIdx[m.GEnd(1)-1] + 1
		sp := text[start:end]
		if skip != nil {
			first := reTabBreak.Split(string(sp))[0]
			var live []rune
			for k, c := range []rune(first) {
				if !noise[start+k] {
					live = append(live, c)
				}
			}
			if skip(m, string(live)) {
				continue
			}
		}
		sps := string(sp)
		if strings.ContainsAny(sps, "\n\r") && prefixRe.MatchString(sps) {
			mn := -1
			for _, ch := range []string{"\n", "\r"} {
				if k := pyFindRunes(sp, ch, 0, -1); k >= 0 && (mn < 0 || k < mn) {
					mn = k
				}
			}
			lineEnd := sort.SearchInts(origIdx, start+mn)
			body = body[:lineEnd-bodyStart]
			end = origIdx[lineEnd-1] + 1
			sp = text[start:end]
			gluedLeft := start > 0 && noise[start-1]
			anyNoise := false
			for k := start; k < end; k++ {
				if noise[k] {
					anyNoise = true
				}
			}
			if !(gluedLeft || anyNoise) || prefixRe.FullMatch(string(body)) == nil {
				continue
			}
		}
		ok := true
		trimmed := []rune(strings.TrimRight(string(sp), "="))
		for k, c := range trimmed {
			if !(noise[start+k] || strings.ContainsRune(tokenBodyChars, c)) {
				ok = false
				break
			}
		}
		if ok && (end >= len(text) || text[end] != '=') {
			out = append(out, span{start, end, false})
		}
	}
	return out
}

func maskControlSplitTokens(s string, mask maskFn, prefixRe, subRe *Re, skip skipFn) string {
	if !reControlChars.MatchString(s) && !strings.ContainsRune(s, 0x9b) {
		return s
	}
	text := []rune(s)
	shadow, noise, origIdx := stripShadow(text)
	if len(shadow) == len(text) {
		return s
	}
	var spans []span
	spans = append(spans, candidateSpans(text, shadow, noise, origIdx, prefixRe, prefixRe, nil)...)
	if subRe != nil {
		spans = append(spans, candidateSpans(text, shadow, noise, origIdx, subRe, prefixRe, skip)...)
	}
	if len(spans) == 0 {
		return s
	}
	if subRe != nil {
		for _, m := range iterWithSwallowed(subRe, text) {
			if skip == nil || !skip(m, m.G(1)) {
				spans = append(spans, span{m.GStart(1), m.GEnd(1), true})
			}
		}
	}
	var out strings.Builder
	pos := 0
	for _, sp := range union(spans) {
		if !sp.plain {
			out.WriteString(string(text[pos:sp.start]))
			var live []rune
			for k := sp.start; k < sp.end; k++ {
				if !noise[k] {
					live = append(live, text[k])
				}
			}
			out.WriteString(mask(string(live)))
			pos = sp.end
		}
	}
	out.WriteString(string(text[pos:]))
	return out.String()
}

func maskPrefixMatches(s string, mask maskFn, subRe *Re, skip func(*M) bool) string {
	text := []rune(s)
	var spans []span
	for _, m := range iterWithSwallowed(subRe, text) {
		if !skip(m) {
			spans = append(spans, span{m.GStart(1), m.GEnd(1), true})
		}
	}
	var out strings.Builder
	pos := 0
	for _, sp := range union(spans) {
		out.WriteString(string(text[pos:sp.start]))
		out.WriteString(mask(string(text[sp.start:sp.end])))
		pos = sp.end
	}
	out.WriteString(string(text[pos:]))
	return out.String()
}

// ---- agent/redact_discord.py ----------------------------------------------------

var (
	reDiscordToken = pat(mDC, "_DISCORD_TOKEN_RE")
	reEscapeTail   = pat(mDC, "_ESCAPE_TAIL_RE")
	discordChars   = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_.-"
)

func mfaLeftOK(text []rune, start int) bool {
	if start == 0 || !strings.ContainsRune(discordChars, text[start-1]) {
		return true
	}
	lo := start - 12
	if lo < 0 {
		lo = 0
	}
	return reEscapeTail.SearchRange(text, lo, start) != nil
}

func isDiscordToken(candidate string) bool {
	head := strings.SplitN(candidate, ".", 2)[0]
	pad := (4 - len(head)%4) % 4
	t := strings.NewReplacer("-", "+", "_", "/").Replace(head + strings.Repeat("=", pad))
	dec, ok := b64DecodeLoose(t)
	if !ok || len(dec) < 17 || len(dec) > 20 {
		return false
	}
	for _, c := range dec {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func redactDiscordTokens(s string, mask maskFn) string {
	text := []rune(s)
	var parts strings.Builder
	pos, any := 0, false
	for _, m := range reDiscordToken.FindAll(s) {
		tok, mfa := m.GOK(1)
		start := m.GStart(1)
		if !mfa {
			tok = m.G(2)
			start = m.GStart(2)
		}
		if start < pos {
			continue
		}
		if mfa && !mfaLeftOK(text, start) || !mfa && !isDiscordToken(tok) {
			continue
		}
		parts.WriteString(string(text[pos:start]))
		parts.WriteString(mask(tok))
		any = true
		pos = start + runeLen(tok)
	}
	if !any {
		return s
	}
	return parts.String() + string(text[pos:])
}

// ---- agent/redact_partial_keys.py -----------------------------------------------

var (
	rePKArmor   = pat(mPK, "_PRIVATE_KEY_ARMOR_RE")
	rePEMBody   = pat(mPK, "_PEM_BODY_LINE_RE")
	rePEMTrailr = pat(mPK, "_PEM_TRAILER_RE")
)

func redactPartialPrivateKeys(text string) string {
	lines := strings.Split(text, "\n")
	drop := map[int]bool{}
	rs := func(s string) string { return strings.TrimRight(s, "\r") }
	for i := range lines {
		m := rePKArmor.Search(lines[i])
		if m == nil {
			continue
		}
		step := 1
		if m.G(1) != "BEGIN" {
			step = -1
		}
		j := i + step
		if step < 0 && j > 0 && rePEMTrailr.FullMatch(rs(lines[j])) != nil && rePEMBody.FullMatch(rs(lines[j-1])) != nil {
			drop[j] = true
			j--
		}
		for 0 <= j && j < len(lines) && !drop[j] && rePEMBody.FullMatch(rs(lines[j])) != nil {
			drop[j] = true
			j += step
		}
		if step > 0 && i+1 < j && j < len(lines) && rePEMTrailr.FullMatch(rs(lines[j])) != nil &&
			strings.HasSuffix(pyRstrip(lines[j]), "=") {
			drop[j] = true
		}
		if j != i+step {
			lines[i] = "[REDACTED PRIVATE KEY]"
		}
	}
	if len(drop) == 0 {
		return text
	}
	var keep []string
	for k, l := range lines {
		if !drop[k] {
			keep = append(keep, l)
		}
	}
	return strings.Join(keep, "\n")
}

// ---- agent/redact_db_url.py -------------------------------------------------------

func isUserinfoPlaceholder(pw string) bool {
	return (strings.HasPrefix(pw, "{") && strings.HasSuffix(pw, "}")) ||
		reDSNPlaceholder.FullMatch(pw) != nil || userinfoWords[pyCasefold(pw)]
}

func isTemplateValue(v string) bool {
	return hasAnyPrefix(v, "{", "${") || isUserinfoPlaceholder(v)
}

func maskQueryParams(query string) string {
	q := []rune(query)
	var out strings.Builder
	pos := 0
	for {
		key := reQueryPwKey.SearchFrom(q, pos)
		if key == nil {
			break
		}
		headEnd := reQueryPwHead.MatchAt(q, key.End()).End()
		head := string(q[key.End():headEnd])
		out.WriteString(string(q[pos:key.End()]))
		if isTemplateValue(head) && reSiblingKey.MatchAt(q, headEnd) != nil {
			out.WriteString(head)
			pos = headEnd
			continue
		}
		pos = reQueryPwRest.MatchAt(q, headEnd).End()
		switch {
		case pos == headEnd && isTemplateValue(head):
			out.WriteString(head)
		case pos > key.End():
			out.WriteString("***")
		}
	}
	out.WriteString(string(q[pos:]))
	return out.String()
}

func redactDBURLQueryPasswords(text string) string {
	return reDBURLQuery.Sub(text, func(m *M) string { return maskQueryParams(m.Group0()) })
}
