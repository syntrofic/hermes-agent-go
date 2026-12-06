// Package pairing is official gateway/pairing.py (v0.23.6): DM pairing codes and
// approved-user lists under $HERMES_HOME/platforms/pairing (or a populated legacy pairing/).
package pairing

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const (
	CodeTTLSeconds    = 3600
	LockoutSeconds    = 3600
	MaxFailedAttempts = 5
)

// Out receives the store's own diagnostic prints (official print(..., flush=True) to stdout).
var Out io.Writer = os.Stdout

// now is time.time(); tests may override.
var now = func() float64 { return float64(time.Now().UnixNano()) / 1e9 }

// LegacyPathHasContent is hermes_constants._legacy_path_has_content.
func LegacyPathHasContent(p string) bool {
	st, err := os.Stat(p)
	if err != nil {
		return !errors.Is(err, os.ErrNotExist) // non-not-found errors: assume occupied
	}
	if !st.IsDir() {
		return true
	}
	ents, err := os.ReadDir(p)
	if err != nil {
		return true
	}
	return len(ents) > 0
}

// HermesDir is hermes_constants.get_hermes_dir(newSub, oldName, home=h).
func HermesDir(h, newSub, oldName string) string {
	old := filepath.Join(h, oldName)
	if LegacyPathHasContent(old) {
		return old
	}
	return filepath.Join(h, newSub)
}

// Store is PairingStore.
type Store struct {
	dir string
}

// Open is PairingStore() for the active HERMES_HOME.
func Open() (*Store, error) {
	h := home.Dir()
	dir := HermesDir(h, "platforms/pairing", "pairing")
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return nil, err
	}
	migrateSplitDirs(h, dir)
	return &Store{dir: dir}, nil
}

// Dir is the resolved storage directory.
func (s *Store) Dir() string { return s.dir }

func (s *Store) pendingPath(p string) string  { return filepath.Join(s.dir, p+"-pending.json") }
func (s *Store) approvedPath(p string) string { return filepath.Join(s.dir, p+"-approved.json") }
func (s *Store) rateLimitPath() string        { return filepath.Join(s.dir, "_rate_limits.json") }

func sameFile(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	if err1 != nil {
		ra, _ = filepath.Abs(a)
	}
	if err2 != nil {
		rb, _ = filepath.Abs(b)
	}
	return ra == rb
}

// migrateSplitDirs is _migrate_split_pairing_dirs: merge the inactive layout into the active one,
// active data winning on key conflicts.
func migrateSplitDirs(h, active string) {
	oldDir := filepath.Join(h, "pairing")
	alternate := oldDir
	if sameFile(active, oldDir) {
		alternate = filepath.Join(h, "platforms", "pairing")
	}
	if _, err := os.Stat(alternate); err != nil || sameFile(active, alternate) {
		return
	}
	os.MkdirAll(active, 0o777)
	matches, _ := filepath.Glob(filepath.Join(alternate, "*.json"))
	for _, src := range matches {
		merged := pyval.NewMap()
		if st, err := os.Stat(src); err == nil && st.Mode().IsRegular() {
			merged = LoadJSON(src)
		}
		if len(merged.Keys) == 0 {
			continue
		}
		dst := filepath.Join(active, filepath.Base(src))
		current := LoadJSON(dst)
		for _, k := range current.Keys {
			merged.Set(k, current.M[k])
		}
		if !pyEqual(merged, current) {
			SaveJSON(dst, merged)
		}
	}
}

// LoadJSON is _load_json_file: a JSON object, {} when missing, malformed or not an object.
func LoadJSON(path string) *pyval.Map {
	b, err := os.ReadFile(path)
	if err != nil {
		return pyval.NewMap()
	}
	v, err := pyval.FromJSON(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")))
	if m, ok := v.(*pyval.Map); ok && err == nil {
		return m
	}
	return pyval.NewMap()
}

// readPendingStrict is _read_pending_strict: (pending, readable).
func readPendingStrict(path string) (*pyval.Map, bool) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return pyval.NewMap(), true
	}
	if err != nil {
		return pyval.NewMap(), false
	}
	v, err := pyval.FromJSON(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")))
	if m, ok := v.(*pyval.Map); ok && err == nil {
		return m, true
	}
	return pyval.NewMap(), false
}

// SaveJSON is atomic_json_write(path, data, mode=0o600): temp file in the same dir, then rename.
func SaveJSON(path string, data *pyval.Map) error {
	dir := filepath.Dir(path)
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	f, err := os.CreateTemp(dir, "."+stem+"_*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			os.Remove(tmp)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.WriteString(dumpIndent2(data)); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// locked is PairingStore._locked: cross-process flock on <dir>/.lock (10 s timeout).
func (s *Store) locked(fn func() error) error {
	f, err := os.OpenFile(filepath.Join(s.dir, ".lock"), os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o666)
	if err != nil {
		return err
	}
	defer f.Close()
	deadline := time.Now().Add(10 * time.Second)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("Timed out waiting for the pairing store lock (%s)", s.dir)
		}
		time.Sleep(50 * time.Millisecond)
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return fn()
}

func entryCreatedAt(v any) (float64, bool) {
	m, ok := v.(*pyval.Map)
	if !ok {
		return 0, false
	}
	return num(m.M["created_at"])
}

func isHashedEntry(v any) bool {
	m, ok := v.(*pyval.Map)
	if !ok {
		return false
	}
	_, a := m.M["salt"]
	_, b := m.M["hash"]
	return a && b
}

func (s *Store) cleanupExpired(platform string) {
	path := s.pendingPath(platform)
	pending := LoadJSON(path)
	t := now()
	live := pyval.NewMap()
	for _, k := range pending.Keys {
		if c, ok := entryCreatedAt(pending.M[k]); ok && t-c <= CodeTTLSeconds {
			live.Set(k, pending.M[k])
		}
	}
	if len(live.Keys) != len(pending.Keys) {
		SaveJSON(path, live)
	}
}

func (s *Store) allPlatforms(suffix string) []string {
	tail := "-" + suffix + ".json"
	ents, _ := os.ReadDir(s.dir)
	var out []string
	for _, e := range ents {
		n := e.Name()
		if strings.HasSuffix(n, tail) {
			p := strings.Replace(n, tail, "", -1)
			if !strings.HasPrefix(p, "_") {
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	return out
}

// Approved is one list_approved row.
type Approved struct {
	Platform string
	UserID   any
	UserName any
}

// ListApproved is list_approved() over every platform.
func (s *Store) ListApproved() []Approved {
	var out []Approved
	for _, p := range s.allPlatforms("approved") {
		m := LoadJSON(s.approvedPath(p))
		for _, uid := range m.Keys {
			row := Approved{Platform: p, UserID: uid}
			if info, ok := m.M[uid].(*pyval.Map); ok {
				if v, ok := info.M["platform"]; ok {
					row.Platform = pyval.Str(v)
				}
				if v, ok := info.M["user_id"]; ok {
					row.UserID = v
				}
				row.UserName = info.M["user_name"]
			}
			out = append(out, row)
		}
	}
	return out
}

// Pending is one list_pending row.
type Pending struct {
	Platform   string
	RequestID  string
	UserID     any
	UserName   any
	AgeMinutes int64
}

// ListPending is list_pending() over every platform (codes are never returned).
func (s *Store) ListPending() ([]Pending, error) {
	var out []Pending
	err := s.locked(func() error {
		for _, p := range s.allPlatforms("pending") {
			s.cleanupExpired(p)
			m := LoadJSON(s.pendingPath(p))
			for _, id := range m.Keys {
				c, ok := entryCreatedAt(m.M[id])
				if !ok {
					continue
				}
				info := m.M[id].(*pyval.Map)
				_, hs := info.M["hash"].(string)
				_, ss := info.M["salt"].(string)
				rid := ""
				if hs && ss {
					rid = id
				}
				uid, ok := info.M["user_id"]
				if !ok {
					uid = ""
				}
				name, ok := info.M["user_name"]
				if !ok {
					name = ""
				}
				out = append(out, Pending{Platform: p, RequestID: rid, UserID: uid, UserName: name,
					AgeMinutes: int64((now() - c) / 60)})
			}
		}
		return nil
	})
	return out, err
}

// ClearPending is clear_pending(): empties every pending file, returns how many entries went.
func (s *Store) ClearPending() (int, error) {
	count := 0
	err := s.locked(func() error {
		for _, p := range s.allPlatforms("pending") {
			count += len(LoadJSON(s.pendingPath(p)).Keys)
			if err := SaveJSON(s.pendingPath(p), pyval.NewMap()); err != nil {
				return err
			}
		}
		return nil
	})
	return count, err
}

// LooksLikeRequestID is looks_like_request_id: 16 hex chars.
func LooksLikeRequestID(v string) bool {
	v = strings.TrimSpace(v)
	if len(v) != 16 {
		return false
	}
	for _, c := range v {
		if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return false
		}
	}
	return true
}

// Result is the {user_id, user_name} an approval returns.
type Result struct {
	UserID   any
	UserName any
}

func hashCode(code string, salt []byte) string {
	h := sha256.Sum256(append(append([]byte{}, salt...), code...))
	return hex.EncodeToString(h[:])
}

func (s *Store) finishApproval(platform string, pending *pyval.Map, key string, entry *pyval.Map) (*Result, error) {
	pending.Delete(key)
	if err := SaveJSON(s.pendingPath(platform), pending); err != nil {
		return nil, err
	}
	s.resetFailedAttempts(platform)
	name, ok := entry.M["user_name"]
	if !ok {
		name = ""
	}
	r := &Result{UserID: entry.M["user_id"], UserName: name}
	if err := s.approveUser(platform, pyval.Str(r.UserID), pyval.Str(r.UserName)); err != nil {
		return nil, err
	}
	return r, nil
}

func (s *Store) approveUser(platform, userID, userName string) error {
	approved := LoadJSON(s.approvedPath(platform))
	norm := normalizeUserID(platform, userID)
	for _, k := range matchingIDs(platform, approved, norm) {
		approved.Delete(k)
	}
	info := pyval.NewMap()
	info.Set("user_name", userName)
	info.Set("approved_at", now())
	approved.Set(norm, info)
	if err := SaveJSON(s.approvedPath(platform), approved); err != nil {
		return err
	}
	syncAllowlistAdd(platform, norm)
	return nil
}

// ApproveCode is approve_code: nil when the code is invalid/expired or the platform is locked out.
func (s *Store) ApproveCode(platform, code string) (*Result, error) {
	var res *Result
	err := s.locked(func() error {
		s.cleanupExpired(platform)
		code = strings.ToUpper(strings.Join(strings.Fields(code), ""))
		if s.IsLockedOut(platform) {
			return nil
		}
		pending := LoadJSON(s.pendingPath(platform))
		for _, id := range pending.Keys {
			e := pending.M[id]
			if !isHashedEntry(e) {
				continue
			}
			m := e.(*pyval.Map)
			saltStr, _ := m.M["salt"].(string)
			salt, err := hex.DecodeString(saltStr)
			if err != nil {
				continue
			}
			want := pyval.Str(m.M["hash"])
			if subtle.ConstantTimeCompare([]byte(hashCode(code, salt)), []byte(want)) == 1 {
				r, err := s.finishApproval(platform, pending, id, m)
				res = r
				return err
			}
		}
		s.recordFailedAttempt(platform)
		return nil
	})
	return res, err
}

// ApproveRequest is approve_request: approve by server-side request id (not lockout-gated).
func (s *Store) ApproveRequest(platform, requestID string) (*Result, error) {
	var res *Result
	err := s.locked(func() error {
		s.cleanupExpired(platform)
		rid := strings.ToLower(strings.TrimSpace(requestID))
		if rid == "" {
			return nil
		}
		pending := LoadJSON(s.pendingPath(platform))
		for _, id := range pending.Keys {
			e := pending.M[id]
			if isHashedEntry(e) && subtle.ConstantTimeCompare([]byte(strings.ToLower(id)), []byte(rid)) == 1 {
				r, err := s.finishApproval(platform, pending, id, e.(*pyval.Map))
				res = r
				return err
			}
		}
		return nil
	})
	return res, err
}

// Revoke is revoke(): drop the user (alias-aware) and invalidate their pending codes.
func (s *Store) Revoke(platform, userID string) (bool, error) {
	found := false
	err := s.locked(func() error {
		path := s.approvedPath(platform)
		approved := LoadJSON(path)
		ids := matchingIDs(platform, approved, userID)
		if len(ids) == 0 {
			return nil
		}
		found = true
		pp := s.pendingPath(platform)
		pending, readable := readPendingStrict(pp)
		var stale []string
		for _, id := range pending.Keys {
			if m, ok := pending.M[id].(*pyval.Map); ok {
				uid, ok := m.M["user_id"]
				if !ok {
					uid = ""
				}
				if userIDsMatch(platform, pyval.Str(uid), userID) {
					stale = append(stale, id)
				}
			}
		}
		for _, id := range stale {
			pending.Delete(id)
		}
		if len(stale) > 0 || !readable {
			if err := SaveJSON(pp, pending); err != nil {
				return err
			}
		}
		for _, id := range ids {
			approved.Delete(id)
		}
		if err := SaveJSON(path, approved); err != nil {
			return err
		}
		syncAllowlistRemove(platform, userID)
		return nil
	})
	return found, err
}

func (s *Store) limits() *pyval.Map { return LoadJSON(s.rateLimitPath()) }

// IsLockedOut is _is_locked_out.
func (s *Store) IsLockedOut(platform string) bool {
	return now() < s.LockoutUntil(platform)
}

// LockoutUntil is _rate_limits.json["_lockout:<platform>"] (0 when unset).
func (s *Store) LockoutUntil(platform string) float64 {
	v, _ := num(s.limits().M["_lockout:"+platform])
	return v
}

func (s *Store) recordFailedAttempt(platform string) {
	l := s.limits()
	key := "_failures:" + platform
	prev, _ := num(l.M[key])
	fails := int64(prev) + 1
	l.Set(key, fails)
	if fails >= MaxFailedAttempts {
		l.Set("_lockout:"+platform, now()+LockoutSeconds)
		l.Set(key, int64(0))
		fmt.Fprintf(Out, "[pairing] Platform %s locked out for %ds after %d failed attempts\n", platform, LockoutSeconds, MaxFailedAttempts)
	}
	SaveJSON(s.rateLimitPath(), l)
}

func (s *Store) resetFailedAttempts(platform string) {
	l := s.limits()
	key := "_failures:" + platform
	if pyTruthy(l.M[key]) {
		l.Set(key, int64(0))
		SaveJSON(s.rateLimitPath(), l)
	}
}

func pyTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case int64:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case *pyval.Map:
		return len(x.Keys) > 0
	}
	return true
}

// Now is time.time() as the store sees it.
func Now() float64 { return now() }
