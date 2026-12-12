package oauth

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Pool row statuses and cooldown TTLs (official agent/credential_pool.py).
const (
	StatusOK                       = "ok"
	StatusExhausted                = "exhausted"
	StatusDead                     = "dead"
	FailureReasonBilling           = "billing"
	FailureReasonBillingUnverified = "billing_unverified"

	exhaustedTTL401     = 5 * 60
	exhaustedTTL429     = 60 * 60
	exhaustedTTLDefault = 60 * 60
	exhaustedTTLSole    = 60
)

var poolStatusFields = []string{
	"last_status", "last_status_at", "last_error_code", "last_error_reason", "last_error_message",
	"last_error_reset_at", "status_cleared_at"}

var poolTokenGenerationFields = []string{
	"access_token", "refresh_token", "expires_at", "expires_at_ms", "expires_in", "obtained_at",
	"last_refresh", "agent_key", "agent_key_expires_at", "agent_key_expires_in", "agent_key_id",
	"agent_key_obtained_at", "agent_key_reused", "scope", "inference_base_url"}

// ReadCredentialPool is official read_credential_pool(None): the profile pool, plus the global
// root's provider lists the profile has no entries for.
func (s *Store) ReadCredentialPool() (*pyval.Map, error) {
	store, err := s.Load()
	if err != nil {
		return nil, err
	}
	pool, _ := mapAt(store, "credential_pool")
	merged := pyval.NewMap()
	if pool != nil {
		merged = copyMap(pool)
	}
	if gp, ok := mapAt(s.loadGlobal(), "credential_pool"); ok {
		for _, k := range gp.Keys {
			entries, ok := gp.M[k].([]any)
			if !ok || len(entries) == 0 {
				continue
			}
			existing, _ := merged.M[k].([]any)
			if len(existing) == 0 && !s.perProfile(k) {
				merged.Set(k, append([]any(nil), entries...))
			}
		}
	}
	return merged, nil
}

// ReadCredentialPoolFor is official read_credential_pool(provider).
func (s *Store) ReadCredentialPoolFor(provider string) ([]any, error) {
	store, err := s.Load()
	if err != nil {
		return nil, err
	}
	if pool, ok := mapAt(store, "credential_pool"); ok {
		if entries, ok := pool.M[provider].([]any); ok && len(entries) > 0 {
			return append([]any(nil), entries...), nil
		}
	}
	if !s.perProfile(provider) {
		if gp, ok := mapAt(s.loadGlobal(), "credential_pool"); ok {
			if entries, ok := gp.M[provider].([]any); ok {
				return append([]any(nil), entries...), nil
			}
		}
	}
	return []any{}, nil
}

// TokenPair is a row's (access_token, refresh_token) generation; a nil field is JSON null/absent.
type TokenPair struct{ Access, Refresh any }

// TokenPairOf is official _credential_token_pair.
func TokenPairOf(row any) TokenPair {
	m, ok := row.(*pyval.Map)
	if !ok {
		return TokenPair{}
	}
	return TokenPair{m.M["access_token"], m.M["refresh_token"]}
}

// TokenPairsByID is official _token_pairs_by_id (token-less rows included).
func TokenPairsByID(rows []any) map[string]TokenPair {
	out := map[string]TokenPair{}
	for id, row := range entryIDs(rows) {
		out[id] = TokenPairOf(row)
	}
	return out
}

// WritePoolOptions are write_credential_pool's keyword arguments.
type WritePoolOptions struct {
	RemovedIDs       []string
	StatusClearedIDs []string
	TokenBases       map[string]TokenPair
}

// WriteCredentialPool is official write_credential_pool: borrowed secrets stripped at the disk
// boundary, rows on disk but absent from entries merged back unless removed, and per row the
// newer on-disk token generation / cooldown kept over a stale in-memory snapshot.
func (s *Store) WriteCredentialPool(provider string, entries []any, opt WritePoolOptions) ([]any, error) {
	removed := nonEmptySet(opt.RemovedIDs)
	cleared := nonEmptySet(opt.StatusClearedIDs)
	var merged []any
	err := s.Update(func(store *pyval.Map) (bool, error) {
		pool := Section(store, "credential_pool")
		sanitized := make([]any, len(entries))
		for i, e := range entries {
			if m, ok := e.(*pyval.Map); ok {
				sanitized[i] = SanitizeBorrowedCredentialPayload(m, provider)
			} else {
				sanitized[i] = e
			}
		}
		existingList, _ := pool.M[provider].([]any)
		existingByID := entryIDs(existingList)
		newIDs := entryIDs(sanitized)
		merged = make([]any, 0, len(sanitized))
		now := float64(time.Now().UnixNano()) / 1e9
		for _, e := range sanitized {
			m, ok := e.(*pyval.Map)
			if !ok {
				merged = append(merged, e)
				continue
			}
			id := idOf(m)
			var base *TokenPair
			if b, ok := opt.TokenBases[id]; ok && id != "" {
				base = &b
			}
			merged = append(merged, mergePoolRowGeneration(m, existingByID[id], provider, base, cleared[id], now))
		}
		for _, d := range existingList {
			dm, ok := d.(*pyval.Map)
			if !ok {
				continue
			}
			id := idOf(dm)
			if _, isNew := newIDs[id]; id != "" && !isNew && !removed[id] {
				merged = append(merged, SanitizeBorrowedCredentialPayload(dm, provider))
			}
		}
		pool.Set(provider, merged)
		return true, nil
	})
	return merged, err
}

func nonEmptySet(xs []string) map[string]bool {
	out := map[string]bool{}
	for _, x := range xs {
		if x != "" {
			out[x] = true
		}
	}
	return out
}

func idOf(m *pyval.Map) string {
	if m == nil {
		return ""
	}
	if !truthy(m.M["id"]) {
		return ""
	}
	if s, ok := m.M["id"].(string); ok {
		return s
	}
	return pyval.Str(m.M["id"])
}

// entryIDs is official _entry_ids (last row wins per id, like the dict comprehension).
func entryIDs(rows []any) map[string]*pyval.Map {
	out := map[string]*pyval.Map{}
	for _, r := range rows {
		if m, ok := r.(*pyval.Map); ok {
			if id := idOf(m); id != "" {
				out[id] = m
			}
		}
	}
	return out
}

func pairEqual(a, b TokenPair) bool {
	return jsonEq(a.Access, b.Access) && jsonEq(a.Refresh, b.Refresh)
}

func jsonEq(a, b any) bool { return pyval.JSONDumps(a) == pyval.JSONDumps(b) }

func mergePoolRowGeneration(entry, disk *pyval.Map, provider string, base *TokenPair, statusCleared bool, now float64) *pyval.Map {
	mergeDisk := disk
	if statusCleared {
		mergeDisk = nil
	}
	diskPair := TokenPair{}
	if disk != nil {
		diskPair = TokenPairOf(disk)
	}
	if base == nil || !(truthy(diskPair.Access) || truthy(diskPair.Refresh)) || pairEqual(diskPair, *base) {
		return mergeDiskCooldownState(entry, mergeDisk, provider, now)
	}
	merged := copyMap(entry)
	take := func(fields []string) {
		for _, f := range fields {
			if v, ok := disk.Get(f); ok {
				merged.Set(f, v)
			} else {
				merged.Delete(f)
			}
		}
	}
	take(poolTokenGenerationFields)
	if !statusCleared && strOf(entry.M["last_status"]) == StatusDead {
		take(append(append([]string(nil), poolStatusFields...), "failure_reason"))
	}
	return mergeDiskCooldownState(merged, mergeDisk, provider, now)
}

func mergeDiskCooldownState(entry, disk *pyval.Map, provider string, now float64) *pyval.Map {
	if disk == nil {
		return entry
	}
	merged := entry
	if mc := MergeModelCooldowns(disk.M["model_cooldowns"], entry.M["model_cooldowns"]); len(mc.Keys) > 0 {
		merged = copyMap(entry)
		merged.Set("model_cooldowns", mc)
	}
	withDiskStatus := func() *pyval.Map {
		out := copyMap(merged)
		for _, f := range poolStatusFields {
			out.Set(f, disk.M[f])
		}
		return out
	}
	memTS, _ := ParseAbsoluteTimestamp(entry.M["last_status_at"])
	clearedTS, _ := ParseAbsoluteTimestamp(disk.M["status_cleared_at"])
	memStatus := strOf(entry.M["last_status"])
	if (memStatus == StatusDead || memStatus == StatusExhausted) && clearedTS > memTS {
		return withDiskStatus()
	}
	diskStatus := strOf(disk.M["last_status"])
	if diskStatus != StatusDead && diskStatus != StatusExhausted {
		return merged
	}
	if truthy(entry.M["access_token"]) && truthy(disk.M["access_token"]) && !jsonEq(entry.M["access_token"], disk.M["access_token"]) {
		return entry
	}
	diskTS, _ := ParseAbsoluteTimestamp(disk.M["last_status_at"])
	if diskTS <= memTS {
		return merged
	}
	if diskStatus == StatusExhausted {
		until, ok := ExhaustedUntil(disk, false)
		if !ok || until <= now {
			return merged
		}
	}
	return withDiskStatus()
}

// MergeModelCooldowns is official merge_model_cooldowns: the latest reset per model (floats).
func MergeModelCooldowns(maps ...any) *pyval.Map {
	out := pyval.NewMap()
	for _, x := range maps {
		m, ok := x.(*pyval.Map)
		if !ok {
			continue
		}
		for _, k := range m.Keys {
			f, ok := numberOf(m.M[k])
			if !ok {
				continue
			}
			prev, _ := out.M[k].(float64)
			if _, has := out.M[k]; !has {
				prev = 0
			}
			out.Set(k, math.Max(f, prev))
		}
	}
	return out
}

// numberOf accepts int/float JSON values (Python isinstance(v, (int, float)), bool included).
func numberOf(v any) (float64, bool) {
	switch x := v.(type) {
	case int64:
		return float64(x), true
	case float64:
		return x, true
	case *big.Int:
		f, _ := new(big.Float).SetInt(x).Float64()
		return f, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// ExhaustedUntil is official _exhausted_until over a pool row.
func ExhaustedUntil(row *pyval.Map, sole bool) (float64, bool) {
	if strOf(row.M["last_status"]) != StatusExhausted {
		return 0, false
	}
	if t, ok := ParseAbsoluteTimestamp(row.M["last_error_reset_at"]); ok {
		return t, true
	}
	// PooledCredential.from_dict normalizes an ISO last_status_at to epoch; numbers stay as-is.
	var at float64
	switch x := row.M["last_status_at"].(type) {
	case string:
		t, ok := ParseAbsoluteTimestamp(x)
		if !ok {
			return 0, false
		}
		at = t
	default:
		f, ok := numberOf(x)
		if !ok || f == 0 {
			return 0, false
		}
		at = f
	}
	var code *int64
	if c, ok := row.M["last_error_code"].(int64); ok {
		code = &c
	}
	return at + exhaustedTTL(code, sole, strOf(row.M["failure_reason"])), true
}

func exhaustedTTL(code *int64, sole bool, reason string) float64 {
	if code != nil && *code == 401 {
		return exhaustedTTL401
	}
	base := float64(exhaustedTTLDefault)
	if code != nil && *code == 429 {
		base = exhaustedTTL429
	}
	is402 := code != nil && *code == 402
	if reason == FailureReasonBillingUnverified && !is402 {
		return math.Min(base, exhaustedTTLSole)
	}
	billing := is402 || reason == FailureReasonBilling
	if sole && !billing {
		return math.Min(base, exhaustedTTLSole)
	}
	return base
}

// ParseAbsoluteTimestamp is official _parse_absolute_timestamp: epoch seconds, epoch ms
// (> 1e12) or ISO-8601 to epoch seconds; ok=false for None/""/non-positive numbers/garbage.
func ParseAbsoluteTimestamp(v any) (float64, bool) {
	switch x := v.(type) {
	case nil:
		return 0, false
	case bool, int64, float64, *big.Int:
		f, _ := numberOf(x)
		if f <= 0 {
			return 0, false
		}
		if f > 1_000_000_000_000 {
			return f / 1000, true
		}
		return f, true
	case string:
		raw := strings.TrimSpace(x)
		if raw == "" {
			return 0, false
		}
		if f, ok := pyFloat(raw); ok {
			if f > 1_000_000_000_000 {
				return f / 1000, true
			}
			return f, true
		}
		if t, ok := PyFromISOFormat(raw); ok {
			return float64(t.UnixNano()) / 1e9, true
		}
	}
	return 0, false
}

// pyFloat is Python float(str) for the decimal/inf/nan forms.
func pyFloat(s string) (float64, bool) {
	t := strings.ReplaceAll(s, "_", "")
	if t != s && (strings.HasPrefix(s, "_") || strings.HasSuffix(s, "_") || strings.Contains(s, "__")) {
		return 0, false
	}
	l := strings.ToLower(strings.TrimLeft(t, "+-"))
	switch l {
	case "inf", "infinity", "nan":
	default:
		if strings.ContainsAny(l, "xpob") {
			return 0, false
		}
	}
	f, err := strconv.ParseFloat(t, 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return f, true
		}
		return 0, false
	}
	return f, true
}

var isoRE = regexp.MustCompile(`^(\d{4})-?(\d{2})-?(\d{2})(?:[T ](\d{2})(?::?(\d{2})(?::?(\d{2})(?:[.,](\d+))?)?)?)?(Z|[+-]\d{2}(?::?\d{2}(?::?\d{2}(?:\.\d+)?)?)?)?$`)

// PyFromISOFormat covers Python 3.11+ datetime.fromisoformat for calendar dates (extended or
// basic), optional time to any fraction digits (truncated to µs), 24:00, and Z/±HH[:MM[:SS]]
// offsets. Naive values are local time, as datetime.timestamp() treats them. ISO week dates
// are not accepted (no pool or auth writer emits them).
func PyFromISOFormat(s string) (time.Time, bool) {
	m := isoRE.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, false
	}
	atoi := func(x string) int { n, _ := strconv.Atoi(x); return n }
	y, mo, d := atoi(m[1]), atoi(m[2]), atoi(m[3])
	h, mi, sec := atoi(m[4]), atoi(m[5]), atoi(m[6])
	us := 0
	if m[7] != "" {
		f := (m[7] + "000000")[:6]
		us = atoi(f)
	}
	loc := time.Local
	if tz := m[8]; tz != "" {
		if tz == "Z" {
			loc = time.UTC
		} else {
			sign := 1
			if tz[0] == '-' {
				sign = -1
			}
			digits := strings.ReplaceAll(tz[1:], ":", "")
			if i := strings.IndexByte(digits, '.'); i >= 0 {
				digits = digits[:i]
			}
			off := atoi(digits[0:2]) * 3600
			if len(digits) >= 4 {
				off += atoi(digits[2:4]) * 60
			}
			if len(digits) >= 6 {
				off += atoi(digits[4:6])
			}
			loc = time.FixedZone("", sign*off)
		}
	}
	if mo < 1 || mo > 12 || d < 1 || d > daysIn(y, mo) || mi > 59 || sec > 59 {
		return time.Time{}, false
	}
	extraDay := 0
	if h == 24 {
		if mi != 0 || sec != 0 || us != 0 {
			return time.Time{}, false
		}
		h, extraDay = 0, 1
	} else if h > 23 {
		return time.Time{}, false
	}
	t := time.Date(y, time.Month(mo), d, h, mi, sec, us*1000, loc).AddDate(0, 0, extraDay)
	return t, true
}

func daysIn(y, m int) int { return time.Date(y, time.Month(m)+1, 0, 0, 0, 0, 0, time.UTC).Day() }

// ---- borrowed-credential sanitizer (official agent/credential_persistence.py) ----

var persistableSources = map[[2]string]bool{
	{"anthropic", "hermes_pkce"}: true, {"minimax-oauth", "oauth"}: true, {"nous", "device_code"}: true,
	{"openrouter", "oauth"}:         true,
	{"openai-codex", "device_code"}: true, {"xai-oauth", "device_code"}: true,
}

var safeSecretishKeys = setOf("secret_fingerprint", "secret_source", "token_type", "scope", "client_id",
	"agent_key_id", "agent_key_expires_at", "agent_key_expires_in", "agent_key_reused", "agent_key_obtained_at",
	"expires_at", "expires_at_ms", "expires_in", "last_refresh", "last_status", "last_status_at",
	"last_error_code", "last_error_reason", "last_error_message", "last_error_reset_at")

var secretValueKeys = setOf("access_token", "refresh_token", "agent_key", "api_key", "apikey", "api_token",
	"auth_token", "authorization", "bearer_token", "client_secret", "credential", "credentials", "id_token",
	"oauth_token", "private_key", "secret_key", "session_token", "password", "secret", "token", "tokens")

var secretValueSuffixes = []string{"_api_key", "_api_token", "_access_token", "_auth_token", "_refresh_token",
	"_bearer_token", "_client_secret", "_id_token", "_oauth_token", "_private_key", "_session_token",
	"_secret_key", "_password", "_secret", "_token", "_key"}

func setOf(xs ...string) map[string]bool {
	m := map[string]bool{}
	for _, x := range xs {
		m[x] = true
	}
	return m
}

// normalizeKey: camelCase boundary (lower/digit then upper) → "_", lower-case, "-"/"." → "_".
func normalizeKey(k string) string {
	k = strings.TrimSpace(k)
	var b strings.Builder
	rs := []rune(k)
	for i, r := range rs {
		if i > 0 && r >= 'A' && r <= 'Z' {
			p := rs[i-1]
			if (p >= 'a' && p <= 'z') || (p >= '0' && p <= '9') {
				b.WriteByte('_')
			}
		}
		b.WriteRune(r)
	}
	out := strings.ToLower(b.String())
	return strings.NewReplacer("-", "_", ".", "_").Replace(out)
}

// IsBorrowedCredentialSource is official is_borrowed_credential_source.
func IsBorrowedCredentialSource(source, provider string) bool {
	ns := strings.ToLower(strings.TrimSpace(source))
	if ns == "" || ns == "manual" || strings.HasPrefix(ns, "manual:") {
		return false
	}
	return !persistableSources[[2]string{strings.ToLower(strings.TrimSpace(provider)), ns}]
}

func isSecretPayloadKey(k string) bool {
	n := normalizeKey(k)
	if n == "" || safeSecretishKeys[n] {
		return false
	}
	if secretValueKeys[n] {
		return true
	}
	for _, suf := range secretValueSuffixes {
		if strings.HasSuffix(n, suf) {
			return true
		}
	}
	return false
}

// FingerprintSecretValue is official fingerprint_secret_value ("sha256:<16 hex>", "" for empty).
func FingerprintSecretValue(v any) string {
	var text string
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		text = x
	default:
		text = pyval.Str(x)
	}
	if text == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(text))
	return "sha256:" + hex.EncodeToString(sum[:])[:16]
}

func credentialSecretFingerprint(p *pyval.Map) string {
	var cands []any
	for _, k := range []string{"agent_key", "access_token", "refresh_token", "api_key", "token", "secret"} {
		cands = append(cands, p.M[k])
	}
	for _, k := range p.Keys {
		if isSecretPayloadKey(k) {
			cands = append(cands, p.M[k])
		}
	}
	for _, c := range cands {
		if fp := FingerprintSecretValue(c); fp != "" {
			return fp
		}
	}
	if s, ok := p.M["secret_fingerprint"].(string); ok && strings.HasPrefix(s, "sha256:") {
		return s
	}
	return ""
}

// SanitizeBorrowedCredentialPayload is official sanitize_borrowed_credential_payload.
func SanitizeBorrowedCredentialPayload(p *pyval.Map, provider string) *pyval.Map {
	result := copyMap(p)
	src := ""
	if v, ok := result.M["source"]; ok && v != nil {
		src = pyval.Str(v)
	}
	if !IsBorrowedCredentialSource(src, provider) {
		return result
	}
	fp := credentialSecretFingerprint(result)
	out := pyval.NewMap()
	for _, k := range result.Keys {
		if !isSecretPayloadKey(k) {
			out.Set(k, result.M[k])
		}
	}
	if fp != "" {
		out.Set("secret_fingerprint", fp)
	}
	return out
}

// ---- suppressed credential sources ----

func suppressedList(sup *pyval.Map, provider string) ([]any, bool) {
	switch x := sup.M[provider].(type) {
	case []any:
		return x, true
	case *pyval.Map:
		l := make([]any, 0, len(x.Keys))
		for _, k := range x.Keys {
			l = append(l, k)
		}
		sup.Set(provider, l)
		return l, true
	}
	return nil, false
}

func containsStr(l []any, s string) int {
	for i, v := range l {
		if vs, ok := v.(string); ok && vs == s {
			return i
		}
	}
	return -1
}

// SuppressCredentialSource is official suppress_credential_source.
func (s *Store) SuppressCredentialSource(provider, source string) error {
	return s.Update(func(store *pyval.Map) (bool, error) {
		sup := Section(store, "suppressed_sources")
		l, ok := suppressedList(sup, provider)
		if !ok {
			l = []any{}
		}
		if containsStr(l, source) < 0 {
			l = append(l, source)
		}
		sup.Set(provider, l)
		return true, nil
	})
}

// IsSourceSuppressed is official is_source_suppressed.
func (s *Store) IsSourceSuppressed(provider, source string) bool {
	store, err := s.Load()
	if err != nil {
		return false
	}
	sup, ok := mapAt(store, "suppressed_sources")
	if !ok {
		return false
	}
	switch x := sup.M[provider].(type) {
	case []any:
		return containsStr(x, source) >= 0
	case *pyval.Map:
		_, has := x.Get(source)
		return has
	case string:
		return strings.Contains(x, source)
	}
	return false
}

// SuppressedCredentialSources is official suppressed_credential_sources (sorted).
func (s *Store) SuppressedCredentialSources(provider string) []string {
	store, err := s.Load()
	if err != nil {
		return nil
	}
	sup, ok := mapAt(store, "suppressed_sources")
	if !ok {
		return nil
	}
	set := map[string]bool{}
	switch x := sup.M[provider].(type) {
	case []any:
		for _, v := range x {
			set[pyval.Str(v)] = true
		}
	case *pyval.Map:
		for _, k := range x.Keys {
			set[k] = true
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// UnsuppressCredentialSource is official unsuppress_credential_source.
func (s *Store) UnsuppressCredentialSource(provider, source string) (bool, error) {
	done := false
	err := s.Update(func(store *pyval.Map) (bool, error) {
		sup, ok := mapAt(store, "suppressed_sources")
		if !ok {
			return false, nil
		}
		l, ok := suppressedList(sup, provider)
		if !ok {
			return false, nil
		}
		i := containsStr(l, source)
		if i < 0 {
			return false, nil
		}
		l = append(l[:i:i], l[i+1:]...)
		if len(l) == 0 {
			sup.Delete(provider)
		} else {
			sup.Set(provider, l)
		}
		if len(sup.Keys) == 0 {
			store.Delete("suppressed_sources")
		}
		done = true
		return true, nil
	})
	return done, err
}
