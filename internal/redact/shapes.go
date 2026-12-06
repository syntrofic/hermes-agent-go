package redact

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

const (
	mR  = "agent.redact"
	mH  = "agent.redact_headers"
	mCS = "agent.redact_credential_stores"
	mDB = "agent.redact_db_url"
	mCN = "agent.redact_connstr"
	mCT = "agent.redact_control_split"
	mDC = "agent.redact_discord"
	mPK = "agent.redact_partial_keys"
	mSP = "agent.redact_spaced_cfg"
	mFD = "agent.redaction.field_dumps"
)

var (
	reEnvAssign          = pat(mR, "_ENV_ASSIGN_RE")
	reEnvAssignLower     = pat(mR, "_ENV_ASSIGN_LOWER_RE")
	reCliFlag            = pat(mR, "_CLI_SECRET_FLAG_RE")
	reCliLoginP          = pat(mR, "_CLI_LOGIN_P_RE")
	reCliArgv            = pat(mR, "_CLI_SECRET_ARGV_RE")
	reCliFlagGate        = pat(mR, "_CLI_SECRET_FLAG_GATE")
	reCliLoginGate       = pat(mR, "_CLI_LOGIN_GATE")
	reCfgSecretWord      = pat(mR, "_CFG_SECRET_WORD_RE")
	reEnvLookupValue     = pat(mR, "_ENV_LOOKUP_VALUE_RE")
	reCfgDotted          = pat(mR, "_CFG_DOTTED_RE")
	reCfgAnchored        = pat(mR, "_CFG_ANCHORED_RE")
	reYamlAssign         = pat(mR, "_YAML_ASSIGN_RE")
	reYamlCfgWord        = pat(mR, "_YAML_CFG_WORD_RE")
	reKeyKeyword         = pat(mR, "_KEY_KEYWORD_RE")
	reStrongKeyKeyword   = pat(mR, "_STRONG_KEY_KEYWORD_RE")
	rePasswordKey        = pat(mR, "_PASSWORD_KEY_RE")
	rePathOrVarValue     = pat(mR, "_PATH_OR_VAR_VALUE_RE")
	reOpaquePathSegment  = pat(mR, "_OPAQUE_PATH_SEGMENT_RE")
	rePasswordWord       = pat(mR, "_PASSWORD_WORD_RE")
	reGluedCredentialEnv = pat(mR, "_GLUED_CREDENTIAL_ENV_RE")
	reJSONField          = pat(mR, "_JSON_FIELD_RE")
	reJSONFieldEscaped   = pat(mR, "_JSON_FIELD_ESCAPED_RE")
	reJSONAnyKey         = pat(mR, "_JSON_ANY_KEY_FIELD_RE")
	reJSONAnyKeyEscaped  = pat(mR, "_JSON_ANY_KEY_FIELD_ESCAPED_RE")
	reJSONKeyNamesFull   = pat(mR, "_JSON_KEY_NAMES_FULL_RE")
	rePythonReprField    = pat(mR, "_PYTHON_REPR_FIELD_RE")
	reTelegram           = pat(mR, "_TELEGRAM_RE")
	rePrivateKey         = pat(mR, "_PRIVATE_KEY_RE")
	reB64Pem             = pat(mR, "_B64_PEM_RE")
	rePGPPrivateKey      = pat(mR, "_PGP_PRIVATE_KEY_RE")
	rePuttyPrivateLines  = pat(mR, "_PUTTY_PRIVATE_LINES_RE")
	reAgeSecretKey       = pat(mR, "_AGE_SECRET_KEY_RE")
	reDBConnstr          = pat(mR, "_DB_CONNSTR_RE")
	reURLBareToken       = pat(mR, "_URL_BARE_TOKEN_RE")
	reWebhookURL         = pat(mR, "_WEBHOOK_URL_RE")
	reJWT                = pat(mR, "_JWT_RE")
	reWebappLink         = pat(mR, "_WEBAPP_LINK_CREDENTIAL_RE")
	reSignalPhone        = pat(mR, "_SIGNAL_PHONE_RE")
	reStrictURLParam     = pat(mR, "_STRICT_URL_PARAM_RE")
	reStrictURLUserinfo  = pat(mR, "_STRICT_URL_USERINFO_RE")
	reURLUserinfoPair    = pat(mR, "_URL_USERINFO_PAIR_RE")
	reNetworkPathUser    = pat(mR, "_NETWORK_PATH_USERINFO_RE")
	reBasicPairAssign    = pat(mR, "_BASIC_PAIR_ASSIGN_RE")
	reVersionTag         = pat(mR, "_VERSION_TAG_RE")
	reWordTag            = pat(mR, "_WORD_TAG_RE")
	reBasicPairName      = pat(mR, "_BASIC_PAIR_NAME_RE")
	reFormBody           = pat(mR, "_FORM_BODY_RE")
	rePrefix             = pat(mR, "_PREFIX_RE")
	rePrefixSub          = pat(mR, "_PREFIX_SUB_RE")
	reLongAlnumRun       = pat(mR, "_LONG_ALNUM_RUN_RE")
	reDisplayControl     = pat(mR, "_DISPLAY_CONTROL_RE")
	reRedactionMarker    = pat(mR, "_REDACTION_MARKER_RE")
	reFlagPlaceholder    = pat(mR, "_FLAG_PLACEHOLDER_RE")
	reConfigPlaceholder  = pat(mR, "_CONFIG_PLACEHOLDER_VALUE_RE")
	reJSONValueSuffix    = pat(mR, "_JSON_VALUE_SUFFIX_RE")
	reZhipu              = pat(mR, "_ZHIPU_API_KEY_RE")
	shellVarRefSrc       = strconst(mR, "_SHELL_VAR_REF")

	sensitiveQueryParams = strset(mR, "_SENSITIVE_QUERY_PARAMS")
	configLiteralValues  = strset(mR, "_CONFIG_LITERAL_VALUES")
	pythonReprSecretKeys = strset(mR, "_PYTHON_REPR_SECRET_KEYS")
	pythonReprEnvSuffix  = strtuple(mR, "_PYTHON_REPR_ENV_SUFFIXES")
	pythonReprCredSuffix = strtuple(mR, "_PYTHON_REPR_CREDENTIAL_SUFFIXES")
	hashAlgoNames        = strset(mR, "_HASH_ALGO_NAMES")
	keySecretQualifiers  = strset(mR, "_KEY_SECRET_QUALIFIERS")
	prefixSubstrings     = strtuple(mR, "_PREFIX_SUBSTRINGS")

	reDSNPlaceholder = pat(mDB, "_DSN_PW_PLACEHOLDER_RE")
	userinfoWords    = strset(mDB, "_USERINFO_PLACEHOLDER_WORDS")
	reDBURLQuery     = pat(mDB, "_DB_URL_QUERY_RE")
	reQueryPwKey     = pat(mDB, "_QUERY_PW_KEY_RE")
	reQueryPwHead    = pat(mDB, "_QUERY_PW_HEAD_RE")
	reQueryPwRest    = pat(mDB, "_QUERY_PW_REST_RE")
	reSiblingKey     = pat(mDB, "_SIBLING_KEY_RE")
)

// ---- word-boundary keyword tests -------------------------------------------

func isWordStart(s []rune, i int) bool {
	if i == 0 {
		return true
	}
	prev, cur := s[i-1], s[i]
	if !unicode.IsLetter(prev) || (unicode.IsUpper(cur) && unicode.IsLower(prev)) {
		return true
	}
	return unicode.IsUpper(cur) && unicode.IsUpper(prev) && i+1 < len(s) && unicode.IsLower(s[i+1])
}

func isWordEnd(s []rune, j int, allowPlural bool) bool {
	if j >= len(s) {
		return true
	}
	cur := s[j]
	if !unicode.IsLetter(cur) || (unicode.IsUpper(cur) && unicode.IsLower(s[j-1])) {
		return true
	}
	return allowPlural && (cur == 's' || cur == 'S') && isWordEnd(s, j+1, false)
}

func hasWordBoundedKeyword(key string, re *Re) bool {
	rs := []rune(key)
	for _, m := range re.FindAll(key) {
		if isWordStart(rs, m.Start()) && isWordEnd(rs, m.End(), true) {
			return true
		}
	}
	return false
}

func hasPasswordKeyword(key string) bool {
	rs := []rune(key)
	for _, m := range rePasswordWord.FindAll(key) {
		if isWordEnd(rs, m.End(), true) {
			return true
		}
	}
	return false
}

func isGluedCredentialEnv(key string) bool {
	return reGluedCredentialEnv.FullMatch(strings.Trim(key, "\"'")) != nil
}

func keyHasSecretKeyword(key string) bool {
	return hasWordBoundedKeyword(key, reKeyKeyword) || hasPasswordKeyword(key) || isGluedCredentialEnv(key)
}

var (
	reHex16   = MustCompile(`[A-Fa-f0-9]+`, 0)
	reOpaque  = MustCompile(`[A-Za-z0-9_./+=-]+`, 0)
	reLower   = MustCompile(`[a-z]`, 0)
	reUpper   = MustCompile(`[A-Z]`, 0)
	reDigit   = MustCompile(`[0-9]`, 0)
	reShellVr = MustCompile(strconst(mR, "_SHELL_VAR_REF"), 0)
)

func looksLikeOpaqueCredential(value string) bool {
	if value == "***" || strings.HasPrefix(value, "«redacted:") {
		return true
	}
	n := runeLen(value)
	if n >= 16 && reHex16.FullMatch(value) != nil {
		return true
	}
	if n >= 20 && reOpaque.FullMatch(value) != nil {
		return true
	}
	if n < 12 {
		return false
	}
	c := 0
	for _, r := range []*Re{reLower, reUpper, reDigit} {
		if r.MatchString(value) {
			c++
		}
	}
	return c >= 2
}

func shouldRedactAssignment(key, value string, checkKeyword bool) bool {
	if reEnvLookupValue.Match(value) != nil {
		return false
	}
	if value == "***" || strings.HasPrefix(value, "«redacted") {
		return false
	}
	if configLiteralValues[strings.ToLower(value)] {
		return false
	}
	if checkKeyword && !keyHasSecretKeyword(key) {
		return false
	}
	passwordKey := hasWordBoundedKeyword(key, rePasswordKey) || hasPasswordKeyword(key)
	if rePathOrVarValue.Match(value) != nil && !passwordKey {
		if value[0] == '$' {
			return false
		}
		opaque := false
		for _, seg := range strings.Split(value, "/") {
			if reOpaquePathSegment.FullMatch(seg) != nil {
				opaque = true
				break
			}
		}
		if !opaque {
			return false
		}
	}
	return passwordKey || hasWordBoundedKeyword(key, reStrongKeyKeyword) || isGluedCredentialEnv(key) ||
		(isQualifiedKeyName(key) && reConfigPlaceholder.FullMatch(value) == nil) ||
		looksLikeOpaqueCredential(value)
}

var (
	reCamelSplit  = MustCompile(`(?<=[a-z0-9])(?=[A-Z])`, 0)
	reNonAlnumRun = MustCompile(`[^A-Za-z0-9]+`, 0)
)

func keyNameWords(key string) []string {
	spaced := reCamelSplit.Sub(key, func(*M) string { return "_" })
	var out []string
	for _, w := range reNonAlnumRun.Split(strings.ToLower(spaced)) {
		if w != "" {
			out = append(out, w)
		}
	}
	return out
}

func isQualifiedKeyName(key string) bool {
	w := keyNameWords(key)
	if len(w) < 2 || w[len(w)-1] != "key" {
		return false
	}
	for _, x := range w[:len(w)-1] {
		if keySecretQualifiers[x] {
			return true
		}
	}
	return false
}

func isPythonReprSecretKey(key string) bool {
	folded := pyCasefold(key)
	if pythonReprSecretKeys[folded] {
		return true
	}
	if pyIsUpperStr(key) && hasAnySuffix(key, pythonReprEnvSuffix...) {
		return true
	}
	if hasAnySuffix(folded, pythonReprCredSuffix...) {
		return true
	}
	return isQualifiedKeyName(key)
}

// IsSecretFieldName is is_secret_field_name.
func IsSecretFieldName(key string) bool { return isPythonReprSecretKey(key) }

// ---- masks -----------------------------------------------------------------

// MaskSecret is mask_secret(value, head, tail, floor, placeholder="***", empty="").
func MaskSecret(value string, head, tail, floor int, placeholder, empty string) string {
	if value != "" {
		value = reDisplayControl.Sub(value, func(*M) string { return "" })
	}
	if value == "" {
		return empty
	}
	rs := []rune(value)
	if len(rs) < floor {
		return placeholder
	}
	return string(rs[:head]) + "..." + string(rs[len(rs)-tail:])
}

func maskToken(token string) string {
	if token == "" {
		return "***"
	}
	return MaskSecret(token, 6, 4, 18, "***", "")
}

func maskTokenNonreusable(token string) string {
	label := ""
	if token != "" {
		for _, s := range prefixSubstrings {
			if strings.HasPrefix(token, s) {
				label = s
				break
			}
		}
	}
	if label != "" {
		return "«redacted:" + label + "…»"
	}
	return "«redacted-secret»"
}

type maskFn func(string) string

// ---- prefix tokens -----------------------------------------------------------

func isOpaquePrefixedToken(token string) bool {
	for _, m := range reLongAlnumRun.FindAll(token) {
		run := m.Group0()
		if (pyIsAlphaStr(run) && (pyIsLowerStr(run) || pyIsUpperStr(run))) || pyIsDigitStr(run) {
			continue
		}
		return true
	}
	return false
}

// isGluedIdentifier is _is_glued_identifier(m, token).
func isGluedIdentifier(m *M, token string, haveToken bool) bool {
	if !haveToken {
		token = m.G(1)
	}
	rs := m.Runes()
	return m.Start() > 0 && (rs[m.Start()-1] == '-' || rs[m.Start()-1] == '_') &&
		!hasAnyPrefix(token, "GOCSPX-", "ya29.", "1//0") && !isOpaquePrefixedToken(token)
}

func hasKnownPrefixSubstring(text string) bool {
	for _, p := range prefixSubstrings {
		if strings.Contains(text, p) {
			return true
		}
	}
	return false
}

// ---- python json helpers -----------------------------------------------------

// pyJSONLoadsString is json.loads('"'+enc+'"'); ok=false on JSONDecodeError.
func pyJSONLoadsString(enc string) (string, bool) {
	for _, r := range enc {
		if r < 0x20 {
			return "", false
		}
	}
	var s string
	if err := json.Unmarshal([]byte(`"`+enc+`"`), &s); err != nil {
		return "", false
	}
	return s, true
}

// pyJSONDumpsBody is json.dumps(s, ensure_ascii=False)[1:-1].
func pyJSONDumpsBody(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// pyUnquotePlus is urllib.parse.unquote_plus (UTF-8, errors="replace").
func pyUnquotePlus(s string) string {
	s = strings.ReplaceAll(s, "+", " ")
	if !strings.Contains(s, "%") {
		return s
	}
	var raw []byte
	b := []byte(s)
	for i := 0; i < len(b); i++ {
		if b[i] == '%' && i+2 < len(b) && isHex(b[i+1]) && isHex(b[i+2]) {
			raw = append(raw, unhex(b[i+1])<<4|unhex(b[i+2]))
			i += 2
			continue
		}
		raw = append(raw, b[i])
	}
	return strings.ToValidUTF8(string(raw), "\uFFFD")
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}
func unhex(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	}
	return c - 'A' + 10
}
