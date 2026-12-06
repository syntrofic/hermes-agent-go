package redact

import (
	"strings"
)

// ---- agent/redact_connstr.py ---------------------------------------------------

var (
	reConnstrSecretKey = pat(mCN, "_CONNSTR_SECRET_KEY_RE")
	reConnstrGate      = pat(mCN, "_CONNSTR_GATE")
	reKVPw             = pat(mCN, "_KV_CONNSTR_PW_RE")
	reKVGate           = pat(mCN, "_KV_CONNSTR_GATE_RE")
	reKVCompanion      = pat(mCN, "_KV_CONNSTR_COMPANION_RE")
	reKVSemicolon      = pat(mCN, "_KV_SEMICOLON_FIELD_RE")
	reFormatSlot       = pat(mCN, "_FORMAT_SLOT_RE")
	wrapperFollowers   = " \t\r\n,;)]}>/.+&|"
)

func closesWrapper(line []rune, j int) bool {
	return j+1 >= len(line) || strings.ContainsRune(wrapperFollowers, line[j+1])
}

func kvValueEnd(line []rune, i int, semicolon bool) int {
	n := len(line)
	if i >= n {
		return i
	}
	c := line[i]
	if semicolon {
		if c == '{' {
			for j := i + 1; j < n; j++ {
				if line[j] == '}' {
					if j+1 < n && line[j+1] == '}' {
						j++
						continue
					}
					return j + 1
				}
			}
			return n
		}
		if c == '"' || c == '\'' {
			for j := i + 1; j < n; j++ {
				if line[j] == c {
					if j+1 < n && line[j+1] == c {
						j++
						continue
					}
					return j + 1
				}
			}
			return n
		}
		j := i
		for j < n && !strings.ContainsRune(";\r\n", line[j]) && !((line[j] == '"' || line[j] == '\'') && closesWrapper(line, j)) {
			j++
		}
		for j > i && (line[j-1] == ' ' || line[j-1] == '\t') {
			j--
		}
		return j
	}
	if c == '"' || c == '\'' {
		j := i + 1
		for j < n {
			if line[j] == '\\' {
				j += 2
				continue
			}
			if line[j] == c {
				return j + 1
			}
			j++
		}
		return n
	}
	j := i
	for j < n {
		if line[j] == '\\' {
			j += 2
			continue
		}
		if strings.ContainsRune(" \t\r\n", line[j]) || ((line[j] == '"' || line[j] == '\'') && closesWrapper(line, j)) {
			break
		}
		j++
	}
	if j > n {
		j = n
	}
	return j
}

func redactKVConnectionLine(s string, codeFile bool) string {
	if !reKVGate.MatchString(s) || !reKVCompanion.MatchString(s) {
		return s
	}
	line := []rune(s)
	semicolon := reKVSemicolon.MatchString(s)
	var out strings.Builder
	pos, scanned, wrote := 0, 0, false
	for _, m := range reKVPw.FindAll(s) {
		if m.Start() < scanned {
			continue
		}
		vstart := m.End()
		vend := kvValueEnd(line, vstart, semicolon)
		value := string(line[vstart:vend])
		eq := pyRfindRunes(line, "=", m.Start(), m.End())
		if value == "" || (!semicolon && (line[m.End()-1] == ' ' || line[m.End()-1] == '\t') && !(line[eq-1] == ' ' || line[eq-1] == '\t')) {
			continue
		}
		scanned = vend
		bare := strings.Trim(value, "\"'")
		if codeFile && hasAnyPrefix(bare, "{", "${") && strings.HasSuffix(bare, "}") &&
			(!semicolon || strings.HasPrefix(bare, "${") || reFormatSlot.FullMatch(bare) != nil) &&
			reKVPw.SearchRange(line, vstart, vend) == nil {
			continue
		}
		vr := []rune(value)
		var masked string
		switch {
		case vr[0] == '{' && semicolon:
			masked = "{***}"
		case (vr[0] == '"' || vr[0] == '\'') && len(vr) > 1 && vr[len(vr)-1] == vr[0]:
			masked = string(vr[0]) + "***" + string(vr[0])
		default:
			masked = "***"
		}
		out.WriteString(string(line[pos:vstart]))
		out.WriteString(masked)
		wrote = true
		pos = vend
	}
	if !wrote {
		return s
	}
	out.WriteString(string(line[pos:]))
	return out.String()
}

func redactKVConnectionStrings(text string, codeFile bool) string {
	var b strings.Builder
	for _, l := range pySplitlinesKeep(text) {
		b.WriteString(redactKVConnectionLine(l, codeFile))
	}
	return b.String()
}

// ---- agent/redact_credential_stores.py --------------------------------------------

var (
	reINISection       = pat(mCS, "_INI_SECTION_RE")
	reAWSCredProcKey   = pat(mCS, "_AWS_CREDENTIAL_PROCESS_KEY_RE")
	reNetrcLine        = pat(mCS, "_NETRC_LINE_RE")
	netrcKeywords      = strset(mCS, "_NETRC_KEYWORDS")
	reNetrcToken       = pat(mCS, "_NETRC_TOKEN_RE")
	reINISpacedAssign  = pat(mCS, "_INI_SPACED_ASSIGN_RE")
	reINIColonAssign   = pat(mCS, "_INI_COLON_ASSIGN_RE")
	reCredentialStore0 = pat(mCS, "_CREDENTIAL_STORE_RES[0]")
	reCredentialStore1 = pat(mCS, "_CREDENTIAL_STORE_RES[1]")
)

type pspan struct{ a, b int }

func awsCredentialProcessKeys(text string) []pspan {
	if !strings.Contains(text, "credential_process") {
		return nil
	}
	header := reINISection.Search(text)
	if header == nil {
		return nil
	}
	rs := []rune(text)
	var out []pspan
	pos := header.End()
	for {
		m := reAWSCredProcKey.SearchFrom(rs, pos)
		if m == nil {
			break
		}
		out = append(out, pspan{m.Start(), m.End()})
		pos = m.End()
		if m.End() == m.Start() {
			pos++
		}
	}
	return out
}

func outsideSpans(text string, spans []pspan, fn func(string) string) string {
	rs := []rune(text)
	var out strings.Builder
	pos := 0
	apply := func(seg string) string {
		if pos != 0 {
			r := []rune(fn("\x00" + seg))
			return string(r[1:])
		}
		return fn(seg)
	}
	for _, sp := range spans {
		out.WriteString(apply(string(rs[pos:sp.a])))
		out.WriteString(string(rs[sp.a:sp.b]))
		pos = sp.b
	}
	out.WriteString(apply(string(rs[pos:])))
	return out.String()
}

func redactCredentialStoreLines(text string, mask maskFn, should func(k, v string) bool) string {
	sub := func(m *M) string {
		v := m.G(2)
		if v == "***" || strings.HasPrefix(v, "«redacted") {
			return m.Group0()
		}
		return m.G(1) + mask(v)
	}
	netrcSub := func(m *M) string {
		line := []rune(m.G(2))
		var out strings.Builder
		pos := 0
		keyword, prev := "", ""
		haveKw, havePrev := false, false
		for _, tok := range reNetrcToken.FindAll(string(line)) {
			value := tok.Group0()
			secret := (haveKw && keyword == "password") || (havePrev && prev == "password" && !netrcKeywords[value])
			bare := strings.TrimLeft(value, "=:")
			if secret && bare != "" && bare != "***" && !strings.HasPrefix(bare, "«redacted") {
				out.WriteString(string(line[pos:tok.Start()]) + mask(value))
				pos = tok.End()
			}
			if haveKw {
				haveKw = false
			} else if netrcKeywords[value] {
				keyword, haveKw = value, true
			}
			prev, havePrev = value, true
		}
		return m.G(1) + out.String() + string(line[pos:])
	}
	iniSub := func(m *M) string {
		key, value := m.G(1), m.G(3)
		if !reCfgSecretWordCS.MatchString(m.G(2)) || !should(key, value) {
			return m.Group0()
		}
		return key + mask(value)
	}
	iniRe := reINISpacedAssign
	if reINISection.MatchString(text) {
		iniRe = reINIColonAssign
	}
	text = outsideSpans(text, awsCredentialProcessKeys(text), func(t string) string { return iniRe.Sub(t, iniSub) })
	text = reNetrcLine.Sub(text, netrcSub)
	text = reCredentialStore0.Sub(text, sub)
	return reCredentialStore1.Sub(text, sub)
}

var reCfgSecretWordCS = pat(mCS, "_CFG_SECRET_WORD_RE")

// ---- agent/redact_spaced_cfg.py -----------------------------------------------------

var (
	reSpacedEq       = pat(mSP, "_SPACED_EQ_RE")
	codeKeywords     = strset(mSP, "_CODE_KEYWORDS")
	reIdentifierPath = pat(mSP, "_IDENTIFIER_PATH_RE")
	reSpacedDotted   = pat(mSP, "_patterns.dotted")
	reSpacedAnchored = pat(mSP, "_patterns.anchored")
	reNotWordDollar  = MustCompile(`[^\w$-]`, 0)
	reNotWordDash    = MustCompile(`[^\w-]`, 0)
)

func keyNamesSecret(name string, dotted bool) bool {
	rs := []rune(name)
	if !dotted {
		var seps []int
		for i, c := range rs {
			if c == '.' || c == ' ' {
				seps = append(seps, i)
			}
		}
		if len(seps) > 0 {
			s0 := seps[0]
			lo := s0 - 3
			if lo < 0 {
				lo = 0
			}
			if len(seps) > 1 || strings.ToLower(rsub(rs, lo, s0)) != "api" || strings.ToLower(rsub(rs, s0+1, s0+4)) != "key" {
				return false
			}
		}
		return reCfgSecretWord.MatchString(name)
	}
	firstDot := pyFindRunes(rs, ".", 0, -1)
	lastDot := pyRfindRunes(rs, ".", 0, len(rs)-1)
	return (firstDot > 0 && reCfgSecretWord.SearchFrom(rs, firstDot+1) != nil) ||
		(lastDot > 0 && reCfgSecretWord.SearchRange(rs, 0, lastDot) != nil)
}

func lastSplit(re *Re, s string) string {
	parts := re.Split(s)
	return parts[len(parts)-1]
}

func isCodeExpression(key, value string) bool {
	folded := pyCasefold(value)
	if strings.ContainsAny(value, "([{") || strings.HasSuffix(value, ";") || codeKeywords[folded] {
		return true
	}
	if folded == pyCasefold(lastSplit(reNotWordDollar, key)) {
		return true
	}
	if !looksLikeOpaqueCredential(value) {
		return true
	}
	hasDigit := false
	for _, c := range value {
		if pyIsDigit(c) {
			hasDigit = true
		}
	}
	return reIdentifierPath.FullMatch(value) != nil && (strings.Contains(value, ".") || !hasDigit)
}

func quotedValueIsSecret(key, value string) bool {
	name := strings.ReplaceAll(lastSplit(reNotWordDash, key), "-", "_")
	if pyCasefold(value) == pyCasefold(name) {
		return false
	}
	if isPythonReprSecretKey(name) {
		return true
	}
	for _, c := range value {
		if pyIsSpace(c) {
			return false
		}
	}
	return looksLikeOpaqueCredential(value)
}

func redactSpacedCfgAssignments(text string, mask maskFn) string {
	sub := func(m *M, dotted bool) string {
		if !keyNamesSecret(m.N("name"), dotted) {
			return m.Group0()
		}
		key := m.N("key")
		qv, quoted := m.NOK("qv")
		value := qv
		if !quoted {
			value = m.N("uv")
		}
		if quoted {
			if !quotedValueIsSecret(key, value) {
				return m.Group0()
			}
		} else if isCodeExpression(key, value) {
			return m.Group0()
		}
		if !shouldRedactAssignment(key, value, true) {
			return m.Group0()
		}
		var s, e int
		if quoted {
			s, e = m.NStart("qv"), m.NEnd("qv")
		} else {
			s, e = m.NStart("uv"), m.NEnd("uv")
		}
		g := []rune(m.Group0())
		return string(g[:s-m.Start()]) + mask(value) + string(g[e-m.Start():])
	}
	if !reSpacedEq.MatchString(text) {
		return text
	}
	text = reSpacedDotted.Sub(text, func(m *M) string { return sub(m, true) })
	return reSpacedAnchored.Sub(text, func(m *M) string { return sub(m, false) })
}

// ---- agent/redaction/field_dumps.py -------------------------------------------------

var reLabelledField = pat(mFD, "_LABELLED_FIELD_RE")

func redactLabelledFields(text string, mask maskFn) string {
	if !strings.Contains(text, ":") || !reLabelledField.MatchString(text) {
		return text
	}
	return reLabelledField.Sub(text, func(m *M) string {
		key, sep, value := m.G(1), m.G(2), m.G(3)
		vr := []rune(value)
		quote := ""
		if len(vr) >= 2 && (vr[0] == '"' || vr[0] == '\'') && vr[len(vr)-1] == vr[0] {
			quote = string(vr[0])
		}
		inner := value
		if quote != "" {
			inner = string(vr[1 : len(vr)-1])
		}
		if inner == "" || reDSNPlaceholder.FullMatch(inner) != nil || (strings.HasPrefix(inner, "{{") && strings.HasSuffix(inner, "}}")) {
			return m.Group0()
		}
		if !keyHasSecretKeyword(key) {
			return m.Group0()
		}
		policyKey := key
		if strings.Contains(sep, "=") && !hasPasswordKeyword(key) {
			policyKey = "api_token"
		}
		if !shouldRedactAssignment(policyKey, inner, true) {
			return m.Group0()
		}
		return key + sep + quote + mask(inner) + quote
	})
}
