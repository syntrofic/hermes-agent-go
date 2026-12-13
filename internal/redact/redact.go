package redact

import (
	"encoding/json"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Options are redact_sensitive_text's keyword flags.
type Options struct {
	Force, CodeFile, FileRead, SecretFile, RedactURLCredentials, KeepPhoneNumbers bool
}

// enabledAtStart mirrors _REDACT_ENABLED: HERMES_REDACT_SECRETS snapshotted at start.
var enabledAtStart = func() bool {
	v, ok := os.LookupEnv("HERMES_REDACT_SECRETS")
	if !ok {
		v = "true"
	}
	switch strings.ToLower(v) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}()

// ---- exact-value registries (agent/redact_vault_values.py, redact_secret_sources.py) ----

var (
	regMu        sync.RWMutex
	vaultValues  []string
	sourceValues []string
	profileVault sync.Map
)

const (
	redactedVaultValue        = "«redacted-vault-secret»"
	redactedSecretSourceValue = "«redacted:secret-source»"
)

func longestFirst(vals []string) []string {
	out := append([]string(nil), vals...)
	sort.SliceStable(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

// SetVaultValues replaces the registered vault values (exact-substring scrub).
func SetVaultValues(vals []string) { regMu.Lock(); vaultValues = longestFirst(vals); regMu.Unlock() }

// SetSecretSourceValues replaces the applied secret-source values.
func SetSecretSourceValues(vals []string) {
	regMu.Lock()
	sourceValues = longestFirst(vals)
	regMu.Unlock()
}

// RegisterProfileVaultValue registers the exact bytes of a server-side vault
// value for one Hermes profile. Values stay in memory and oldest entries are
// evicted after 64 registrations, matching the upstream privacy boundary.
func RegisterProfileVaultValue(profile, value string) {
	if profile == "" || value == "" {
		return
	}
	regMu.Lock()
	defer regMu.Unlock()
	raw, _ := profileVault.LoadOrStore(profile, &[]string{})
	values := raw.(*[]string)
	normalized := strings.ReplaceAll(strings.ReplaceAll(value, "\r", ""), "\n", "")
	next := make([]string, 0, len(*values)+2)
	appendValue := func(v string) {
		if v == "" {
			return
		}
		for i, old := range next {
			if old == v {
				next = append(next[:i], next[i+1:]...)
				break
			}
		}
		next = append(next, v)
	}
	for _, v := range append(*values, value, normalized) {
		appendValue(v)
	}
	if len(next) > 64 {
		next = next[len(next)-64:]
	}
	*values = next
}

// ClearProfileVaultValues drops the memory-only registry for a profile.
func ClearProfileVaultValues(profile string) {
	regMu.Lock()
	profileVault.Delete(profile)
	regMu.Unlock()
}

// RedactProfileVaultValues performs only exact-value scrubbing. Preview and
// browser output crosses this boundary before generic credential redaction.
func RedactProfileVaultValues(profile, text string) string {
	if text == "" {
		return text
	}
	regMu.RLock()
	raw, ok := profileVault.Load(profile)
	var values []string
	if ok {
		values = append([]string(nil), (*raw.(*[]string))...)
	}
	regMu.RUnlock()
	return scrubExact(text, longestFirst(values), redactedVaultValue)
}

// RedactPreviewJSON applies profile-scoped exact vault redaction to every
// string in a JSON result. The depth marker is the upstream fail-closed value.
func RedactPreviewJSON(profile, raw string) string {
	if strings.TrimSpace(raw) == "" {
		return raw
	}
	if !json.Valid([]byte(raw)) {
		return RedactProfileVaultValues(profile, raw)
	}
	value, err := pyval.FromJSON([]byte(raw))
	if err != nil {
		return RedactProfileVaultValues(profile, raw)
	}
	value = redactProfileValue(profile, value, 0)
	return pyval.JSONDumps(value)
}

func redactProfileValue(profile string, value any, depth int) any {
	if depth >= 320 {
		return "[redacted: nesting limit]"
	}
	switch v := value.(type) {
	case *pyval.Map:
		out := pyval.NewMap()
		for _, key := range v.Keys {
			out.Set(RedactProfileVaultValues(profile, key), redactProfileValue(profile, v.M[key], depth+1))
		}
		return out
	case string:
		return RedactProfileVaultValues(profile, v)
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = redactProfileValue(profile, v[i], depth+1)
		}
		return out
	default:
		return value
	}
}

func scrubExact(text string, vals []string, marker string) string {
	for _, v := range vals {
		if v != "" && strings.Contains(text, v) {
			text = strings.ReplaceAll(text, v, marker)
		}
	}
	return text
}

// SensitiveText is redact_sensitive_text(text, **opts).
func SensitiveText(text string, o Options) string {
	if text == "" {
		return text
	}
	regMu.RLock()
	text = scrubExact(scrubExact(text, vaultValues, redactedVaultValue), sourceValues, redactedSecretSourceValue)
	regMu.RUnlock()
	if !(o.Force || enabledAtStart) {
		return text
	}
	return CredentialShapes(text, o)
}

// Force is redact_sensitive_text(text, force=True).
func Force(text string) string { return SensitiveText(text, Options{Force: true}) }

// CredentialShapes is redact_credential_shapes.
func CredentialShapes(text string, o Options) string {
	codeFile := (o.CodeFile || o.FileRead) && !o.SecretFile
	text = redactPrivateKeyBlocks(text)
	if hasKnownPrefixSubstring(text) {
		prefixSub := maskFn(maskToken)
		if o.FileRead {
			prefixSub = maskTokenNonreusable
		}
		text = maskControlSplitTokens(text, prefixSub, rePrefix, rePrefixSub, func(m *M, f string) bool { return isGluedIdentifier(m, f, true) })
		text = maskPrefixMatches(text, prefixSub, rePrefixSub, func(m *M) bool { return isGluedIdentifier(m, "", false) })
	}
	mask := maskFn(maskToken)
	if o.FileRead {
		mask = maskTokenNonreusable
	}
	if strings.Contains(text, ".") {
		text = reZhipu.Sub(text, func(m *M) string { return mask(m.G(1)) })
		text = redactDiscordTokens(text, mask)
	}
	var awsLines []pspan
	if o.SecretFile {
		text = redactCredentialStoreLines(text, mask, func(k, v string) bool { return shouldRedactAssignment(k, v, true) })
		awsLines = awsCredentialProcessKeys(text)
	}
	if !codeFile {
		text = outsideSpans(text, awsLines, func(t string) string { return redactAssignments(t, o.FileRead) })
	}
	var flagMask maskFn
	if o.FileRead {
		flagMask = maskTokenNonreusable
	}
	text = redactCliSecrets(text, flagMask)
	text = redactLabelledFields(text, mask)

	if o.Force && strings.Contains(text, "=") {
		text = reBasicPairAssign.Sub(text, func(m *M) string {
			password, ok := m.GOK(4)
			if !ok || !reBasicPairName.MatchString(m.G(1)) || !isBasicPairPassword(password) {
				return m.Group0()
			}
			if hashAlgoNames[strings.ToLower(m.G(3))] || isUserinfoPlaceholder(password) {
				return m.Group0()
			}
			return m.G(1) + "=" + m.G(2) + m.G(3) + ":***" + m.G(2)
		})
	}
	text = redactAuthorizationHeaders(text, maskToken)
	if strings.Contains(text, ":") {
		text = redactHeaderCredentials(text)
		text = reTelegram.Sub(text, redactTelegramToken)
	}
	if strings.Contains(text, "://") {
		text = redactURLCredentials(text, codeFile, o.FileRead)
	}
	if o.Force && strings.Contains(text, "//") {
		text = reNetworkPathUser.Sub(text, func(m *M) string {
			if isUserinfoPlaceholder(m.G(3)) {
				return m.Group0()
			}
			return m.G(1) + m.G(2) + ":***@"
		})
	}
	if reKVGate.MatchString(text) {
		text = redactKVConnectionStrings(text, codeFile)
	}
	if strings.Contains(text, "eyJ") {
		text = reJWT.Sub(text, func(m *M) string { return maskToken(m.Group0()) })
	}
	if strings.Contains(text, "hermes-session=") || strings.Contains(text, "/webapp/launch#") {
		text = reWebappLink.Sub(text, func(m *M) string { return m.G(1) + "***" })
	}
	if o.RedactURLCredentials {
		text = redactStrictURLCredentials(text)
	}
	if strings.Contains(text, "&") && strings.Contains(text, "=") {
		text = redactFormBody(text)
	}
	if strings.Contains(text, "+") && !o.KeepPhoneNumbers {
		text = reSignalPhone.Sub(text, func(m *M) string {
			p := []rune(m.G(1))
			keep := 4
			if len(p) <= 8 {
				keep = 2
			}
			return string(p[:keep]) + "****" + string(p[len(p)-keep:])
		})
	}
	return text
}

func isBasicPairPassword(pw string) bool {
	if reVersionTag.MatchString(pw) || reWordTag.FullMatch(pw) != nil {
		return false
	}
	if runeLen(pw) < 8 {
		return false
	}
	for _, c := range pw {
		if pyIsAlphaStr(string(c)) {
			return true
		}
	}
	return false
}

func redactTelegramToken(m *M) string {
	boundary := m.N("boundary")
	_, csi := m.NOK("csi")
	if runeLen(boundary) > 2 && !csi {
		var hexs string
		if boundary[0] == '%' {
			hexs = boundary[1:]
		} else {
			hexs = boundary[2:]
		}
		v, err := strconv.ParseInt(hexs, 16, 64)
		if err == nil {
			if v > 0x10FFFF {
				return m.Group0()
			}
			c := rune(v)
			if strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz_", c) || pyIsDecimal(c) {
				return m.Group0()
			}
		}
	}
	return boundary + m.N("bot") + m.N("id") + ":***"
}

// ---- private keys --------------------------------------------------------------

func isB64PemKey(blob string) bool {
	padded := blob + strings.Repeat("=", (4-len(blob)%4)%4)
	dec, ok := b64DecodeLoose(padded)
	if !ok {
		return false
	}
	if len(dec) > 64 {
		dec = dec[:64]
	}
	s := string(dec)
	return strings.HasPrefix(s, "-----BEGIN") && strings.Contains(s, "PRIVATE KEY")
}

func redactPrivateKeyBlocks(text string) string {
	const marker = "[REDACTED PRIVATE KEY]"
	lit := func(*M) string { return marker }
	if strings.Contains(text, "-----BEGIN") && strings.Contains(text, "-----END") {
		text = rePrivateKey.Sub(text, lit)
	}
	if strings.Contains(text, "PRIVATE KEY-----") {
		text = redactPartialPrivateKeys(text)
	}
	if strings.Contains(text, "LS0tLS1CRUdJTi") {
		text = reB64Pem.Sub(text, func(m *M) string {
			if isB64PemKey(m.Group0()) {
				return marker
			}
			return m.Group0()
		})
	}
	if strings.Contains(text, "END PGP PRIVATE KEY BLOCK") {
		text = rePGPPrivateKey.Sub(text, lit)
	}
	if strings.Contains(text, "Private-Lines:") {
		text = rePuttyPrivateLines.Sub(text, func(m *M) string { return m.G(1) + marker + m.N("eol") })
	}
	if strings.Contains(text, "AGE-SECRET-KEY-1") {
		text = reAgeSecretKey.Sub(text, lit)
	}
	return text
}

// ---- CLI flags ------------------------------------------------------------------

func isRedactionMarker(m *M, value string) bool {
	if value == "[REDACTED" {
		rs := m.Runes()
		e := m.NEnd("value")
		return strings.HasPrefix(string(rs[e:]), " PRIVATE KEY]")
	}
	return reRedactionMarker.FullMatch(value) != nil
}

func isFlagPlaceholder(v string) bool {
	return v[0] != '\'' && v[0] != '"' && reFlagPlaceholder.FullMatch(v) != nil
}

func isFlagPathReference(flag, value string) bool {
	if rePasswordKey.MatchString(flag) || !hasAnyPrefix(value, "/", "~", "./", "../") {
		return false
	}
	for _, seg := range strings.Split(value, "/") {
		if reOpaquePathSegment.FullMatch(seg) != nil {
			return false
		}
	}
	return true
}

func maskFlagValue(m *M, mask maskFn) string {
	value := m.N("value")
	stripped := strings.Trim(value, "'\"")
	if stripped == "" || isRedactionMarker(m, pyStrip(stripped)) {
		return m.Group0()
	}
	if strings.ContainsRune("$<{%", []rune(stripped)[0]) {
		return m.Group0()
	}
	if pyIsDigitStr(stripped) {
		return m.Group0()
	}
	if m.r == reCliFlag || m.r == reCliArgv {
		word := value
		if m.r == reCliArgv {
			word = stripped
		}
		if !strings.Contains(m.N("sep"), "=") && isFlagPlaceholder(word) {
			return m.Group0()
		}
		if isFlagPathReference(m.N("flag"), stripped) {
			return m.Group0()
		}
	}
	if mask == nil {
		mask = maskToken
	}
	masked := mask(stripped)
	g := []rune(m.Group0())
	s, e := m.NStart("value")-m.Start(), m.NEnd("value")-m.Start()
	return string(g[:s]) + masked + string(g[e:])
}

func redactCliSecrets(text string, mask maskFn) string {
	sub := func(m *M) string { return maskFlagValue(m, mask) }
	if strings.Contains(text, "=") || strings.Contains(text, " ") {
		if reCliFlagGate.MatchString(text) {
			text = reCliFlag.Sub(text, sub)
		}
		if reCliLoginGate.MatchString(text) {
			text = reCliLoginP.Sub(text, sub)
		}
	}
	if strings.Contains(text, ",") && reCliFlagGate.MatchString(text) {
		text = reCliArgv.Sub(text, sub)
	}
	if reConnstrGate.MatchString(text) {
		text = reConnstrSecretKey.Sub(text, sub)
	}
	return text
}

// ---- assignments ------------------------------------------------------------------

func redactPythonReprFields(text string) string {
	return rePythonReprField.Sub(text, func(m *M) string {
		key := m.N("key")
		if !isPythonReprSecretKey(key) {
			return m.Group0()
		}
		var prefix, quote, value string
		if sv, ok := m.NOK("single_value"); ok {
			prefix, quote, value = m.N("single_prefix"), "'", sv
		} else {
			prefix, quote, value = m.N("double_prefix"), `"`, m.N("double_value")
		}
		if reEnvLookupValue.Match(value) != nil {
			return m.Group0()
		}
		if strings.Contains(value, "***") || strings.HasPrefix(value, "«redacted:") {
			return m.Group0()
		}
		return "'" + key + "'" + m.N("sep") + prefix + quote + "***" + quote
	})
}

func redactJSONStringValue(m *M, mask maskFn) string {
	enc := m.G(2)
	value, ok := pyJSONLoadsString(enc)
	if !ok {
		value = enc
	}
	if !jsonHeaderValueIsCredential(m.G(1), value) {
		return m.Group0()
	}
	return m.G(1) + pyJSONDumpsBody(mask(value)) + m.G(3)
}

func redactUnterminatedJSONStringValue(m *M, mask maskFn) string {
	enc := m.G(2)
	value, ok := pyJSONLoadsString(enc)
	if !ok {
		value = enc
	}
	return m.G(1) + pyJSONDumpsBody(mask(value))
}

// assignmentSub keeps the match unless groups[0]/groups[-1] need redaction.
func assignmentSub(render func(g []string) string, checkKeyword bool) func(*M) string {
	return func(m *M) string {
		g, _ := m.Groups()
		if !shouldRedactAssignment(g[0], g[len(g)-1], checkKeyword) {
			return m.Group0()
		}
		return render(g)
	}
}

func jsonAffixedKeySecret(key, value string) bool {
	if reJSONKeyNamesFull.FullMatch(key) != nil {
		return false
	}
	if !(hasWordBoundedKeyword(key, reYamlCfgWord) || hasPasswordKeyword(key)) {
		return false
	}
	if reDSNPlaceholder.FullMatch(value) != nil || !shouldRedactAssignment(key, value, true) {
		return false
	}
	return isPythonReprSecretKey(reJSONValueSuffix.Sub(key, func(*M) string { return "" }))
}

func redactAssignments(text string, nonreusable bool) string {
	mask := maskFn(maskToken)
	if nonreusable {
		mask = maskTokenNonreusable
	}
	if strings.Contains(text, "=") {
		text = redactCookieAssignments(text, mask)
		if !strings.Contains(text, "://") && reCfgSecretWord.MatchString(text) {
			text = redactSpacedCfgAssignments(text, mask)
		}
		env := assignmentSub(func(g []string) string { return g[0] + "=" + g[1] + mask(g[2]) + g[1] }, true)
		text = reEnvAssign.Sub(text, env)
		if !strings.Contains(text, "://") {
			text = reEnvAssignLower.Sub(text, env)
		}
		if !strings.Contains(text, "://") && reCfgSecretWord.MatchString(text) {
			text = reCfgDotted.Sub(text, env)
			text = reCfgAnchored.Sub(text, env)
			text = redactSpacedCfgAssignments(text, mask)
		}
	}
	if strings.Contains(text, ":") && strings.Contains(text, `"`) {
		for _, p := range []*Re{reSecretHeaderJSON, reCookieHeaderJSON} {
			text = p.Sub(text, func(m *M) string { return redactJSONStringValue(m, mask) })
		}
		for _, p := range []*Re{reSecretHeaderJSONUnt, reCookieHeaderJSONUnt} {
			text = p.Sub(text, func(m *M) string { return redactUnterminatedJSONStringValue(m, mask) })
		}
		rj := assignmentSub(func(g []string) string { return g[0] + `: "` + mask(g[1]) + `"` }, false)
		text = reJSONField.Sub(text, func(m *M) string {
			g1 := []rune(m.G(1))
			if strings.ToLower(string(g1[1:len(g1)-1])) == "apikey" {
				return m.Group0()
			}
			return rj(m)
		})
		if strings.Contains(text, `\"`) {
			text = reJSONFieldEscaped.Sub(text, assignmentSub(func(g []string) string {
				return g[0] + ": " + g[1] + `"` + mask(g[2]) + g[1] + `"`
			}, false))
		}
		text = reJSONAnyKey.Sub(text, func(m *M) string {
			if !jsonAffixedKeySecret(m.G(2), m.G(3)) {
				return m.Group0()
			}
			return m.G(1) + `: "` + mask(m.G(3)) + `"`
		})
		if strings.Contains(text, `\"`) {
			text = reJSONAnyKeyEscaped.Sub(text, func(m *M) string {
				if !jsonAffixedKeySecret(m.G(3), m.G(4)) {
					return m.Group0()
				}
				return m.G(1) + ": " + m.G(2) + `"` + mask(m.G(4)) + m.G(2) + `"`
			})
		}
	}
	if strings.Contains(text, ":") && strings.Contains(text, "'") {
		text = redactPythonReprFields(text)
	}
	if strings.Contains(text, ":") && !strings.Contains(text, "://") {
		text = reYamlAssign.Sub(text, func(m *M) string {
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
			rest := inner
			if quote == "" {
				rs := m.Runes()
				eol := pyFindRunes(rs, "\n", m.GStart(3), -1)
				if eol < 0 {
					eol = len(rs)
				}
				rest = pyRstrip(string(rs[m.GStart(3):eol]))
			}
			named := quote != "" || (!strings.Contains(rest, "-") && IsReferenceValue(rest))
			rr := []rune(rest)
			helm := len(rr) >= 2 && string(rr[:2]) == "{{" && strings.HasSuffix(rest, "}}")
			if quote != "" && inner == "" || named && (reDSNPlaceholder.FullMatch(rest) != nil || helm) {
				return m.Group0()
			}
			if !shouldRedactAssignment(key, inner, true) {
				return m.Group0()
			}
			return key + sep + quote + mask(inner) + quote
		})
	}
	return text
}

// ---- URLs ---------------------------------------------------------------------------

func redactURLCredentials(text string, codeFile, fileRead bool) string {
	text = reDBConnstr.Sub(text, func(m *M) string {
		pw := m.G(2)
		if codeFile && strings.HasPrefix(pw, "{") && strings.HasSuffix(pw, "}") {
			return m.Group0()
		}
		if strings.HasSuffix(m.G(1), "://:") && reDSNPlaceholder.FullMatch(pw) != nil {
			return m.Group0()
		}
		return m.G(1) + "***" + m.G(3)
	})
	text = redactDBURLQueryPasswords(text)
	text = reWebhookURL.Sub(text, func(m *M) string {
		mask := maskFn(maskToken)
		if fileRead {
			mask = maskTokenNonreusable
		}
		g, ok := m.Groups()
		for i := 0; i+1 < len(g); i += 2 {
			if ok[i] && g[i] != "" {
				return g[i] + mask(g[i+1])
			}
		}
		return m.Group0()
	})
	text = reURLBareToken.Sub(text, func(m *M) string { return m.G(1) + maskToken(m.G(2)) + m.G(3) })
	return reURLUserinfoPair.Sub(text, func(m *M) string {
		user, pw, found := strings.Cut(m.G(2), ":")
		if !found || pw == "" || isUserinfoPlaceholder(pw) {
			return m.Group0()
		}
		return m.G(1) + user + ":***@"
	})
}

func decodeURLParamName(name string) string {
	d := name
	for i := 0; i < 3; i++ {
		n := pyUnquotePlus(d)
		if n == d {
			break
		}
		d = n
	}
	return d
}

func canonicalURLParamName(name string) string {
	f := pyCasefold(decodeURLParamName(name))
	if sensitiveQueryParams[f] {
		return f
	}
	return strings.ReplaceAll(f, "-", "_")
}

func isSensitiveURLParam(name string) bool {
	if sensitiveQueryParams[canonicalURLParamName(name)] {
		return true
	}
	d := strings.ReplaceAll(decodeURLParamName(name), "-", "_")
	return reJSONKeyNamesFull.FullMatch(d) != nil || isPythonReprSecretKey(reJSONValueSuffix.Sub(d, func(*M) string { return "" }))
}

func redactStrictURLCredentials(text string) string {
	text = reStrictURLParam.Sub(text, func(m *M) string {
		if isSensitiveURLParam(m.G(2)) {
			return m.G(1) + m.G(2) + "=***"
		}
		return m.Group0()
	})
	return reStrictURLUserinfo.Sub(text, func(*M) string { return "//***:***@" })
}

// LogURLs is redact_log_urls (enabled-state from the start snapshot).
func LogURLs(text string) string {
	if text == "" || !strings.Contains(text, "://") || !enabledAtStart {
		return text
	}
	return redactStrictURLCredentials(text)
}

func redactQueryString(q string) string {
	if q == "" {
		return q
	}
	parts := strings.Split(q, "&")
	for i, pair := range parts {
		key, _, sep := strings.Cut(pair, "=")
		if sep && sensitiveQueryParams[strings.ToLower(key)] {
			parts[i] = key + "=***"
		}
	}
	return strings.Join(parts, "&")
}

func redactFormBody(text string) string {
	if text == "" || strings.Contains(text, "\n") || !strings.Contains(text, "&") || reFormBody.Match(pyStrip(text)) == nil {
		return text
	}
	return redactQueryString(pyStrip(text))
}

// DerivedText is redact_derived_text.
func DerivedText(text string) string {
	return SensitiveText(text, Options{Force: true, RedactURLCredentials: true})
}

var (
	reBearerResidue = pat(mR, "_BEARER_RESIDUE_RE")
	reEnvDumpLine   = pat(mR, "_ENV_DUMP_LINE_RE")
)

// ForEgress is redact_for_egress.
func ForEgress(text string, urls, keepPhoneNumbers bool) string {
	text = SensitiveText(text, Options{Force: true, RedactURLCredentials: urls, KeepPhoneNumbers: keepPhoneNumbers})
	if strings.Contains(strings.ToLower(text), "earer") {
		text = reBearerResidue.Sub(text, func(*M) string { return "Bearer [redacted]" })
	}
	return text
}

// CodeOutput is redact_code_output (execute_code stdout/stderr).
func CodeOutput(output string, force bool) string {
	red := SensitiveText(output, Options{Force: force, CodeFile: true})
	if red == "" || !strings.Contains(red, "=") || !(force || enabledAtStart) {
		return red
	}
	maskEnv := assignmentSub(func(g []string) string { return g[0] + "=" + g[1] + maskToken(g[2]) + g[1] }, true)
	return reEnvDumpLine.Sub(red, func(m *M) string {
		prefix, key, value := m.G(1), m.G(2), m.G(3)
		vr := []rune(value)
		quote := ""
		if len(vr) > 1 && (vr[0] == '\'' || vr[0] == '"') && vr[len(vr)-1] == vr[0] {
			quote = string(vr[0])
		}
		inner := value
		if quote != "" {
			inner = string(vr[1 : len(vr)-1])
		}
		if shouldRedactAssignment(key, inner, true) {
			return prefix + key + "=" + quote + maskToken(inner) + quote
		}
		return reEnvAssign.Sub(m.Group0(), maskEnv)
	})
}
