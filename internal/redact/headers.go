package redact

import "strings"

// agent/redact_headers.py

var (
	reReferenceValue      = pat(mH, "_REFERENCE_VALUE_RE")
	reAlnumRun            = pat(mH, "_ALNUM_RUN_RE")
	reAuthHeader          = pat(mH, "_AUTH_HEADER_RE")
	reAuthGate            = pat(mH, "_AUTH_GATE_RE")
	reSecretHeaderLine    = pat(mH, "_SECRET_HEADER_LINE_RE")
	reSecretHeaderInline  = pat(mH, "_SECRET_HEADER_INLINE_RE")
	reSecretHeaderDQ      = pat(mH, "_SECRET_HEADER_DOUBLE_QUOTED_RE")
	reSecretHeaderSQ      = pat(mH, "_SECRET_HEADER_SINGLE_QUOTED_RE")
	reSecretHeaderCurl    = pat(mH, "_SECRET_HEADER_UNQUOTED_CURL_RE")
	reSecretHeaderJSON    = pat(mH, "_SECRET_HEADER_JSON_RE")
	reSecretHeaderJSONUnt = pat(mH, "_SECRET_HEADER_JSON_UNTERMINATED_RE")
	reCookieHeaderLine    = pat(mH, "_COOKIE_HEADER_LINE_RE")
	reCookieHeaderDQ      = pat(mH, "_COOKIE_HEADER_DOUBLE_QUOTED_RE")
	reCookieHeaderSQ      = pat(mH, "_COOKIE_HEADER_SINGLE_QUOTED_RE")
	reCookieHeaderCurl    = pat(mH, "_COOKIE_HEADER_UNQUOTED_CURL_RE")
	reCookieHeaderJSON    = pat(mH, "_COOKIE_HEADER_JSON_RE")
	reCookieHeaderJSONUnt = pat(mH, "_COOKIE_HEADER_JSON_UNTERMINATED_RE")
	reCookieHeaderInline  = pat(mH, "_COOKIE_HEADER_INLINE_RE")
	reMaskedValue         = pat(mH, "_MASKED_VALUE_RE")
	reCookieAssign        = pat(mH, "_COOKIE_ASSIGN_RE")
	reCurlHeaderBefore    = MustCompile(`(?:-H|--header)(?:[ \t]*|=)["']?$`, pyI)
	reCurlHeaderPrevLine  = MustCompile(`(?:^|[ \t])(?:-H|--header)(?:[ \t]+|=).*\\[ \t]*$`, pyI)
)

func isReferenceMatch(m *M) bool {
	if m == nil {
		return false
	}
	if _, ok := m.NOK("name"); ok {
		return true
	}
	for _, r := range reAlnumRun.FindAll(m.Group0()) {
		run := r.Group0()
		if runeLen(run) >= 16 || !pyIsAlphaStr(run) {
			return false
		}
	}
	return true
}

// IsReferenceValue is is_reference_value.
func IsReferenceValue(value string) bool {
	return isReferenceMatch(reReferenceValue.FullMatch(strings.Trim(pyStrip(value), "\"'")))
}

func referenceAt(text []rune, pos int) bool {
	m := reReferenceValue.MatchAt(text, pos)
	return m != nil && isReferenceMatch(m) && (m.End() == len(text) || strings.ContainsRune(" \t\r\n\"'", text[m.End()]))
}

func redactAuthorizationHeaders(text string, mask maskFn) string {
	if !reAuthGate.MatchString(text) {
		return text
	}
	rs := []rune(text)
	return reAuthHeader.Sub(text, func(m *M) string {
		g3 := m.G(3)
		if IsReferenceValue(g3) || (strings.HasPrefix(g3, "$(") && referenceAt(rs, m.GStart(3))) {
			return m.Group0()
		}
		return m.G(1) + m.G(2) + mask(g3)
	})
}

func redactInlineSecretHeader(m *M) string {
	rs := m.Runes()
	lo := m.Start() - 32
	if lo < 0 {
		lo = 0
	}
	if reCurlHeaderBefore.MatchString(string(rs[lo:m.Start()])) {
		return m.Group0()
	}
	if IsReferenceValue(m.G(2)) || referenceAt(rs, m.GStart(2)) {
		return m.Group0()
	}
	return m.G(1) + "***"
}

func redactHeaderLineValue(m *M) string {
	rs := m.Runes()
	lineStart := pyRfindRunes(rs, "\n", 0, m.Start()) + 1
	if lineStart > 0 {
		prevStart := pyRfindRunes(rs, "\n", 0, lineStart-1) + 1
		previous := strings.TrimRight(string(rs[prevStart:lineStart-1]), "\r")
		if strings.HasSuffix(pyRstrip(previous), "\\") && reCurlHeaderPrevLine.MatchString(previous) {
			return m.Group0()
		}
	}
	if reMaskedValue.Match(m.G(2)) != nil || IsReferenceValue(m.G(2)) {
		return m.Group0()
	}
	return m.G(1) + "***"
}

func redactHeaderCredentials(text string) string {
	text = reSecretHeaderLine.Sub(text, redactHeaderLineValue)
	quoted := func(m *M) string {
		if IsReferenceValue(m.G(3)) {
			return m.Group0()
		}
		return m.G(1) + m.G(2) + "***" + m.G(4)
	}
	text = reSecretHeaderDQ.Sub(text, quoted)
	text = reSecretHeaderSQ.Sub(text, quoted)
	text = reSecretHeaderCurl.Sub(text, func(m *M) string {
		if IsReferenceValue(m.G(2)) {
			return m.Group0()
		}
		return m.G(1) + "***"
	})
	text = reSecretHeaderInline.Sub(text, redactInlineSecretHeader)
	text = reCookieHeaderLine.Sub(text, redactHeaderLineValue)
	cq := func(m *M) string { return m.G(1) + m.G(2) + "***" + m.G(4) }
	text = reCookieHeaderDQ.Sub(text, cq)
	text = reCookieHeaderSQ.Sub(text, cq)
	text = reCookieHeaderCurl.Sub(text, func(m *M) string { return m.G(1) + "***" })
	return reCookieHeaderInline.Sub(text, func(m *M) string { return m.G(1) + "***" })
}

func cookieValueIsCredential(value string, qualified bool) bool {
	if strings.HasPrefix(value, "«redacted") {
		return false
	}
	key := "cookie"
	if qualified {
		key = "session_token"
	}
	return (strings.Contains(value, "=") && !strings.HasPrefix(value, "$")) || shouldRedactAssignment(key, value, false)
}

func jsonHeaderValueIsCredential(key, value string) bool {
	if strings.Contains(strings.ToLower(key), "cookie") {
		return cookieValueIsCredential(value, false)
	}
	return !(value == "***" || strings.HasPrefix(value, "«redacted") || reEnvLookupValue.Match(value) != nil ||
		reShellVr.FullMatch(value) != nil)
}

func redactCookieAssignments(text string, mask maskFn) string {
	return reCookieAssign.Sub(text, func(m *M) string {
		q, hasQ := m.NOK("q")
		tail := m.N("tail")
		joined := !hasQ || tail != ""
		var value string
		if joined {
			value = string([]rune(m.Group0())[runeLen(m.G(1)):])
		} else {
			value = m.N("quoted")
		}
		if !cookieValueIsCredential(value, strings.Contains(m.G(1), "_")) {
			return m.Group0()
		}
		if joined {
			q = ""
		}
		return m.G(1) + q + mask(value) + q
	})
}
