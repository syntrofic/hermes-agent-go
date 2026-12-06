// Package oauth is the credential core shared by provider runtimes and the `hermes auth`
// commands: the auth.json token store (official hermes_cli/auth.py persistence layer), the
// credential pool, and the OAuth grant primitives (PKCE, device code, refresh).
package oauth

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const (
	// StoreVersion is official AUTH_STORE_VERSION.
	StoreVersion = 1
	// LockTimeout is official AUTH_LOCK_TIMEOUT_SECONDS.
	LockTimeout = 15 * time.Second
	// DefaultNousPortalURL is official DEFAULT_NOUS_PORTAL_URL.
	DefaultNousPortalURL = "https://portal.nousresearch.com"
)

var staleNousPortalHosts = map[string]bool{"api.nousresearch.com": true}

// Store is one auth.json plus, in profile mode, the global-root auth.json it falls back to
// (read-only per provider, written through only by refreshes of state read from there).
type Store struct {
	Path string
	// GlobalPath is the root store in profile mode; empty when the profile is the root.
	GlobalPath string
	// Now stamps updated_at (default time.Now).
	Now func() time.Time
	// PerProfile reports providers whose pool never falls back to the global store
	// (official pool_is_per_profile: external_process agent-CLI logins). Default: none.
	PerProfile func(provider string) bool
}

// DefaultStore is the store of the active HERMES_HOME.
func DefaultStore() *Store { return StoreAt(home.Dir(), home.DefaultRoot()) }

// StoreAt builds the store for hermesHome with root as the default (global) root.
func StoreAt(hermesHome, root string) *Store {
	s := &Store{Path: filepath.Join(hermesHome, "auth.json")}
	if root != "" && !samePath(hermesHome, root) {
		s.GlobalPath = filepath.Join(root, "auth.json")
	}
	return s
}

func samePath(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	if err1 != nil {
		ra = filepath.Clean(a)
	}
	if err2 != nil {
		rb = filepath.Clean(b)
	}
	if ra == rb {
		return true
	}
	sa, e1 := os.Stat(a)
	sb, e2 := os.Stat(b)
	return e1 == nil && e2 == nil && os.SameFile(sa, sb)
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Store) perProfile(p string) bool { return s.PerProfile != nil && s.PerProfile(p) }

// LockPath is auth_path.with_suffix(".lock").
func LockPath(authPath string) string {
	ext := filepath.Ext(authPath)
	return strings.TrimSuffix(authPath, ext) + ".lock"
}

// ErrLockTimeout wraps lock timeouts ("Timed out waiting for auth store lock (<path>)").
var ErrLockTimeout = errors.New("lock timeout")

type lockTimeoutError struct{ msg string }

func (e *lockTimeoutError) Error() string { return e.msg }
func (e *lockTimeoutError) Unwrap() error { return ErrLockTimeout }

// FileLock is official _file_lock: an exclusive flock on lockPath polled every 50ms until
// max(1s, timeout), the holder's pid stamped into the file while held and cleared on release.
// It is not reentrant: flock is per open file, so nested Lock calls on one path in one process
// wait on each other; callers hold one transaction at a time (Update / ProviderTx).
func FileLock(lockPath string, timeout time.Duration, timeoutMessage string) (unlock func(), err error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o666)
	if err != nil {
		return nil, err
	}
	if timeout < time.Second {
		timeout = time.Second
	}
	deadline := time.Now().Add(timeout)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EACCES) && !errors.Is(err, syscall.EDEADLK) {
			f.Close()
			return nil, err
		}
		if !time.Now().Before(deadline) {
			hint := lockHolderHint(lockPath)
			f.Close()
			if hint != "" {
				return nil, &lockTimeoutError{timeoutMessage + "; " + hint}
			}
			return nil, &lockTimeoutError{timeoutMessage}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if f.Truncate(0) == nil {
		_, _ = f.WriteString(strconv.Itoa(os.Getpid()) + "\n")
	}
	return func() {
		_ = f.Truncate(0)
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}

func lockHolderHint(lockPath string) string {
	b, err := os.ReadFile(lockPath)
	if err != nil {
		return ""
	}
	b = bytes.TrimPrefix(b, []byte("\ufeff"))
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return ""
	}
	pid, err := strconv.Atoi(fields[0])
	if err != nil || pid <= 0 || pid == os.Getpid() {
		return ""
	}
	if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return ""
	}
	return fmt.Sprintf("another hermes process (pid %d) probably still holds it", pid)
}

// LockFile takes the store lock of one auth.json path.
func LockFile(authPath string, timeout time.Duration) (func(), error) {
	lp := LockPath(authPath)
	return FileLock(lp, timeout, fmt.Sprintf("Timed out waiting for auth store lock (%s)", lp))
}

// Lock takes this store's lock (official _auth_store_lock).
func (s *Store) Lock(timeout time.Duration) (func(), error) { return LockFile(s.Path, timeout) }

// EmptyStore is {"version": 1, "providers": {}}.
func EmptyStore() *pyval.Map {
	m := pyval.NewMap()
	m.Set("version", int64(StoreVersion))
	m.Set("providers", pyval.NewMap())
	return m
}

// LoadFile is official _load_auth_store(path): a missing file is the empty store; an unreadable
// file is an error (never degraded to empty, which the next save would turn into data loss);
// unparseable content is preserved as auth.json.corrupt and read as empty; the legacy
// {"systems": {"nous_portal": ...}} shape is converted; a stale Nous portal URL is migrated.
func LoadFile(path string) (*pyval.Map, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return EmptyStore(), nil
	}
	if err != nil {
		return nil, err
	}
	v, perr := parseJSONDoc(raw)
	if perr != nil {
		_ = copyPreserving(path, strings.TrimSuffix(path, filepath.Ext(path))+".json.corrupt")
		return EmptyStore(), nil
	}
	m, ok := v.(*pyval.Map)
	if ok {
		_, provOK := mapAt(m, "providers")
		_, poolOK := mapAt(m, "credential_pool")
		if provOK || poolOK {
			if _, has := m.Get("providers"); !has {
				m.Set("providers", pyval.NewMap())
			}
			if providers, ok := mapAt(m, "providers"); ok {
				migrateStaleNousPortalURL(providers)
			}
			return m, nil
		}
		if systems, ok := mapAt(m, "systems"); ok {
			out := EmptyStore()
			providers := pyval.NewMap()
			if np, ok := systems.Get("nous_portal"); ok {
				providers.Set("nous", np)
			}
			out.Set("providers", providers)
			if len(providers.Keys) > 0 {
				out.Set("active_provider", "nous")
			} else {
				out.Set("active_provider", nil)
			}
			return out, nil
		}
	}
	return EmptyStore(), nil
}

// parseJSONDoc decodes utf-8-sig JSON as Python json.loads would (one document, no trailing data).
func parseJSONDoc(raw []byte) (any, error) {
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if !utf8Valid(raw) {
		return nil, errors.New("invalid utf-8")
	}
	trimmed := bytes.TrimRight(raw, " \t\r\n")
	v, err := pyval.FromJSON(trimmed)
	if err != nil {
		return nil, err
	}
	// pyval.FromJSON reads the first value; reject trailing garbage like json.loads.
	if !validSingleJSON(trimmed) {
		return nil, errors.New("extra data")
	}
	return v, nil
}

func copyPreserving(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, st.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	_ = os.Chmod(dst, st.Mode().Perm())
	_ = os.Chtimes(dst, st.ModTime(), st.ModTime())
	return out.Close()
}

func migrateStaleNousPortalURL(providers *pyval.Map) {
	nous, ok := mapAt(providers, "nous")
	if !ok {
		return
	}
	stored := strings.TrimSpace(strOf(nous.M["portal_base_url"]))
	if stored == "" {
		return
	}
	if u, err := url.Parse(stored); err == nil && staleNousPortalHosts[strings.ToLower(u.Hostname())] {
		nous.Set("portal_base_url", DefaultNousPortalURL)
	}
}

// Load reads this store's auth.json.
func (s *Store) Load() (*pyval.Map, error) { return LoadFile(s.Path) }

// loadGlobal is official _load_global_auth_store: {} when absent, unreadable or not profile mode.
func (s *Store) loadGlobal() *pyval.Map {
	if s.GlobalPath == "" {
		return pyval.NewMap()
	}
	if _, err := os.Stat(s.GlobalPath); err != nil {
		return pyval.NewMap()
	}
	m, err := LoadFile(s.GlobalPath)
	if err != nil {
		return pyval.NewMap()
	}
	return m
}

// SaveFile is official _save_auth_store: version and updated_at stamped, JSON indent=2
// (ensure_ascii=False) written atomically as 0600 under a parent tightened to 0700.
func SaveFile(path string, store *pyval.Map, now time.Time) error {
	store.Set("version", int64(StoreVersion))
	store.Set("updated_at", PyISOFormatUTC(now))
	return SavePrivateJSON(path, store)
}

// Save persists store to this store's path.
func (s *Store) Save(store *pyval.Map) error { return SaveFile(s.Path, store, s.now()) }

// SavePrivateJSON is official _save_private_json + atomic_json_write(mode=0o600, fsync_dir=True).
func SavePrivateJSON(path string, v any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	secureParentDir(path)
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	tmp, err := os.CreateTemp(dir, "."+stem+"_*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.WriteString(JSONIndent2(v)); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	ok = true
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}

func secureParentDir(path string) {
	parent, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return
	}
	if r, err := filepath.EvalSymlinks(parent); err == nil {
		parent = r
	}
	if parent == "/" || len(strings.Split(strings.Trim(parent, "/"), "/")) < 2 {
		return
	}
	_ = os.Chmod(parent, 0o700)
}

// PyISOFormatUTC is datetime.now(UTC).isoformat(): microseconds omitted when zero, +00:00.
func PyISOFormatUTC(t time.Time) string {
	t = t.UTC()
	if us := t.Nanosecond() / 1000; us != 0 {
		return t.Format("2006-01-02T15:04:05") + fmt.Sprintf(".%06d+00:00", us)
	}
	return t.Format("2006-01-02T15:04:05") + "+00:00"
}

// Update runs one locked read-modify-write transaction on this store; fn returns whether to save.
func (s *Store) Update(fn func(store *pyval.Map) (bool, error)) error {
	unlock, err := s.Lock(LockTimeout)
	if err != nil {
		return err
	}
	defer unlock()
	store, err := s.Load()
	if err != nil {
		return err
	}
	save, err := fn(store)
	if err != nil || !save {
		return err
	}
	return s.Save(store)
}

// Section is official _store_section: store[key] as a dict, replacing a non-dict in place.
func Section(store *pyval.Map, key string) *pyval.Map {
	if m, ok := mapAt(store, key); ok {
		return m
	}
	m := pyval.NewMap()
	store.Set(key, m)
	return m
}

func providerStateIn(store *pyval.Map, provider string) *pyval.Map {
	if store == nil {
		return nil
	}
	providers, ok := mapAt(store, "providers")
	if !ok {
		return nil
	}
	st, ok := mapAt(providers, provider)
	if !ok {
		return nil
	}
	return copyMap(st)
}

// ProviderStateWithSource is official _load_provider_state_with_source: the profile's state,
// else the global root's, plus the path it came from ("" when absent).
func (s *Store) ProviderStateWithSource(store *pyval.Map, provider string) (*pyval.Map, string) {
	if st := providerStateIn(store, provider); st != nil {
		return st, s.Path
	}
	if st := providerStateIn(s.loadGlobal(), provider); st != nil {
		return st, s.GlobalPath
	}
	return nil, ""
}

// ProviderState is official get_provider_auth_state.
func (s *Store) ProviderState(provider string) (*pyval.Map, error) {
	store, err := s.Load()
	if err != nil {
		return nil, err
	}
	st, _ := s.ProviderStateWithSource(store, provider)
	return st, nil
}

// ProviderTx is official _provider_state_transaction: the store lock, then (when the state
// lives in the global root) that store's lock too, with the state re-read under it.
func (s *Store) ProviderTx(provider string, timeout time.Duration, fn func(store, state *pyval.Map, source string) error) error {
	unlock, err := s.Lock(timeout)
	if err != nil {
		return err
	}
	defer unlock()
	store, err := s.Load()
	if err != nil {
		return err
	}
	state, source := s.ProviderStateWithSource(store, provider)
	if source == "" || samePath(source, s.Path) {
		return fn(store, state, source)
	}
	unlock2, err := LockFile(source, timeout)
	if err != nil {
		return err
	}
	defer unlock2()
	src, err := LoadFile(source)
	if err != nil {
		return err
	}
	return fn(store, providerStateIn(src, provider), source)
}

// StoreProviderState is official _store_provider_state (in memory).
func StoreProviderState(store *pyval.Map, provider string, state *pyval.Map, setActive bool) {
	Section(store, "providers").Set(provider, state)
	if setActive {
		store.Set("active_provider", provider)
	}
}

// SaveActiveProviderState is official _save_active_provider_state.
func (s *Store) SaveActiveProviderState(provider string, state *pyval.Map) error {
	return s.Update(func(store *pyval.Map) (bool, error) {
		StoreProviderState(store, provider, state, true)
		return true, nil
	})
}

// SaveProviderStateToSource is official _save_provider_state_to_source: a refreshed state goes
// back to the store it was read from, never changing active_provider. Call inside ProviderTx.
func (s *Store) SaveProviderStateToSource(store *pyval.Map, provider string, state *pyval.Map, source string) error {
	if source == "" || samePath(source, s.Path) {
		StoreProviderState(store, provider, state, false)
		return s.Save(store)
	}
	// The caller (ProviderTx) already holds the source's lock.
	target, err := LoadFile(source)
	if err != nil {
		return err
	}
	StoreProviderState(target, provider, copyMap(state), false)
	return SaveFile(source, target, s.now())
}

// MarkProviderActiveIfUnset is official mark_provider_active_if_unset.
func (s *Store) MarkProviderActiveIfUnset(provider string) error {
	return s.Update(func(store *pyval.Map) (bool, error) {
		if strings.TrimSpace(strOf(store.M["active_provider"])) != "" {
			return false, nil
		}
		store.Set("active_provider", provider)
		return true, nil
	})
}

// ClearProviderAuth is official clear_provider_auth ("" = the active provider).
func (s *Store) ClearProviderAuth(provider string) (bool, error) {
	cleared := false
	err := s.Update(func(store *pyval.Map) (bool, error) {
		target := provider
		if target == "" {
			target = strOf(store.M["active_provider"])
			if !truthy(store.M["active_provider"]) {
				return false, nil
			}
		}
		for _, sec := range []string{"providers", "credential_pool"} {
			entries := Section(store, sec)
			if _, ok := entries.Get(target); ok {
				entries.Delete(target)
				cleared = true
			}
		}
		if ap, ok := store.M["active_provider"].(string); ok && ap == target {
			store.Set("active_provider", nil)
			cleared = true
		}
		return cleared, nil
	})
	return cleared, err
}

// DeactivateProvider is official deactivate_provider.
func (s *Store) DeactivateProvider() error {
	return s.Update(func(store *pyval.Map) (bool, error) {
		store.Set("active_provider", nil)
		return true, nil
	})
}

func mapAt(m *pyval.Map, k string) (*pyval.Map, bool) {
	if m == nil {
		return nil, false
	}
	v, ok := m.M[k].(*pyval.Map)
	return v, ok
}

func copyMap(m *pyval.Map) *pyval.Map {
	out := pyval.NewMap()
	for _, k := range m.Keys {
		out.Set(k, m.M[k])
	}
	return out
}

func strOf(v any) string {
	s, _ := v.(string)
	return s
}

// truthy is Python bool() for JSON values.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case int64:
		return x != 0
	case float64:
		return x != 0
	case []any:
		return len(x) > 0
	case *pyval.Map:
		return len(x.Keys) > 0
	}
	return true
}
