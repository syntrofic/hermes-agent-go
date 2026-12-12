package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official tools/skills_hub.py hub paths, resolved per call so a -p profile override is honored.
func SkillsDir() string     { return filepath.Join(home.Dir(), "skills") }
func HubDir() string        { return filepath.Join(SkillsDir(), ".hub") }
func LockFilePath() string  { return filepath.Join(HubDir(), "lock.json") }
func QuarantineDir() string { return filepath.Join(HubDir(), "quarantine") }
func AuditLogPath() string  { return filepath.Join(HubDir(), "audit.log") }
func TapsFilePath() string  { return filepath.Join(HubDir(), "taps.json") }
func IndexCacheDir() string { return filepath.Join(HubDir(), "index-cache") }

// ProfileHub confines install and audit operations to a chosen profile,
// without rebinding the process environment used by concurrent sessions.
type ProfileHub struct{ Skills string }

func HubForProfile(dir string) ProfileHub               { return ProfileHub{Skills: filepath.Join(dir, "skills")} }
func defaultHub() ProfileHub                            { return HubForProfile(home.Dir()) }
func (h ProfileHub) BundledManifest() map[string]string { return h.readManifest() }
func (h ProfileHub) Dir() string                        { return filepath.Join(h.Skills, ".hub") }
func (h ProfileHub) QuarantineDir() string              { return filepath.Join(h.Dir(), "quarantine") }

// EnsureHubDirs is official ensure_hub_dirs.
func EnsureHubDirs() error { return defaultHub().Ensure() }

func (h ProfileHub) Ensure() error {
	for _, path := range []string{h.Skills, h.Dir(), h.QuarantineDir(), filepath.Join(h.Dir(), "index-cache")} {
		if isSymlink(path) {
			return fmt.Errorf("Unsafe skill directory: %s", path)
		}
		if err := os.MkdirAll(path, 0755); err != nil {
			return err
		}
	}
	for _, f := range [][2]string{
		{"lock.json", "{\"version\": 1, \"installed\": {}}\n"},
		{"audit.log", ""},
		{"taps.json", "{\"taps\": []}\n"},
	} {
		path := filepath.Join(h.Dir(), f[0])
		if isSymlink(path) || isSymlink(path+".lock") {
			return fmt.Errorf("Unsafe hub path: %s", path)
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if os.IsExist(err) {
			if info, e := os.Lstat(path); e != nil || !info.Mode().IsRegular() {
				return fmt.Errorf("Unsafe hub path: %s", path)
			}
			continue
		}
		if err != nil {
			return err
		}
		_, err = file.WriteString(f[1])
		closeErr := file.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

type jsonState struct {
	path  string
	empty func() *pyval.Map
}

func (s jsonState) read() *pyval.Map {
	b, err := os.ReadFile(s.path)
	if err == nil {
		b = []byte(strings.TrimPrefix(string(b), "\ufeff"))
		if v, err := pyval.FromJSON(b); err == nil {
			if m, ok := v.(*pyval.Map); ok {
				return m
			}
			// Official json.loads of a non-dict then .get() raises; treat like corrupt (EMPTY).
		}
	}
	return s.empty()
}

func (s jsonState) write(m *pyval.Map, ensureASCII bool) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	return AtomicWritePreserve(s.path, []byte(PyJSONIndent(m, 2, ensureASCII)+"\n"))
}

// update is official _JsonStateFile._update: re-read, mutate and save under "<path>.lock" flock.
func (s jsonState) update(mutate func(*pyval.Map) bool, ensureASCII bool) (bool, error) {
	unlock := lockFile(s.path + ".lock")
	defer unlock()
	data := s.read()
	if !mutate(data) {
		return false, nil
	}
	return true, s.write(data, ensureASCII)
}

func lockFile(path string) func() {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return func() {}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		return func() {}
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if err != syscall.EWOULDBLOCK || time.Now().After(deadline) {
			// Official degrades to an unlocked update rather than failing the caller.
			f.Close()
			return func() {}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return func() { syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }
}

// AtomicWritePreserve is utils.atomic_write_text(preserve_mode=True).
func AtomicWritePreserve(path string, data []byte) error { return AtomicWrite(path, data, true) }

// AtomicWrite is utils.atomic_write_text: a new target gets 0644 (umask 022); an existing one keeps
// its bits with preserve, else mkstemp's 0600.
func AtomicWrite(path string, data []byte, preserve bool) error {
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = 0o600
		if preserve {
			mode = st.Mode().Perm()
		}
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ---- taps.json ----

// Taps is official TapsManager.
type Taps struct{ st jsonState }

func NewTaps() Taps {
	return Taps{jsonState{TapsFilePath(), func() *pyval.Map {
		m := pyval.NewMap()
		m.Set("taps", []any{})
		return m
	}}}
}

// List is list_taps(): raw dict rows.
func (t Taps) List() []any {
	l, _ := t.st.read().M["taps"].([]any)
	return l
}

func tapRepo(v any) any {
	if m, ok := v.(*pyval.Map); ok {
		return m.M["repo"]
	}
	return nil
}

func (t Taps) Add(repo, path string) (bool, error) {
	return t.st.update(func(d *pyval.Map) bool {
		taps, _ := d.M["taps"].([]any)
		if _, has := d.M["taps"]; !has {
			taps = []any{}
		}
		for _, x := range taps {
			if tapRepo(x) == repo {
				return false
			}
		}
		row := pyval.NewMap()
		row.Set("repo", repo)
		row.Set("path", path)
		d.Set("taps", append(taps, row))
		return true
	}, true)
}

func (t Taps) Remove(repo string) (bool, error) {
	return t.st.update(func(d *pyval.Map) bool {
		taps, _ := d.M["taps"].([]any)
		kept := []any{}
		for _, x := range taps {
			if tapRepo(x) != repo {
				kept = append(kept, x)
			}
		}
		d.Set("taps", kept)
		return len(kept) != len(taps)
	}, true)
}

// ---- lock.json ----

// LockFile is official HubLockFile.
type LockFile struct{ st jsonState }

func NewLockFile() LockFile { return defaultHub().Lock() }
func (h ProfileHub) Lock() LockFile {
	return LockFile{jsonState{filepath.Join(h.Dir(), "lock.json"), func() *pyval.Map {
		m := pyval.NewMap()
		m.Set("version", int64(1))
		m.Set("installed", pyval.NewMap())
		return m
	}}}
}

func (l LockFile) Load() *pyval.Map { return l.st.read() }

func (l LockFile) installed(d *pyval.Map) *pyval.Map {
	m, _ := d.M["installed"].(*pyval.Map)
	if m == nil {
		m = pyval.NewMap()
		d.Set("installed", m)
	}
	return m
}

// LockEntry is one list_installed() row ({"name": name, **entry}).
type LockEntry struct {
	Name string
	M    *pyval.Map
}

func (e LockEntry) Str(k string) string {
	if e.M == nil {
		return ""
	}
	s, _ := e.M.M[k].(string)
	return s
}

func (e LockEntry) Has(k string) bool { _, ok := e.M.M[k]; return ok }

func (l LockFile) ListInstalled() []LockEntry {
	ins := l.installed(l.Load())
	var out []LockEntry
	for _, k := range ins.Keys {
		m, _ := ins.M[k].(*pyval.Map)
		if m == nil {
			m = pyval.NewMap()
		}
		out = append(out, LockEntry{k, m})
	}
	return out
}

func (l LockFile) Get(name string) (LockEntry, bool) {
	ins := l.installed(l.Load())
	m, ok := ins.M[name].(*pyval.Map)
	if !ok {
		return LockEntry{}, false
	}
	return LockEntry{name, m}, true
}

func (l LockFile) RecordUninstall(name string) error {
	_, err := l.st.update(func(d *pyval.Map) bool {
		l.installed(d).Delete(name)
		return true
	}, false)
	return err
}

// Record stores an already-shaped entry (record_install's dict) under name.
func (l LockFile) Record(name string, entry *pyval.Map) error {
	_, err := l.st.update(func(d *pyval.Map) bool {
		l.installed(d).Set(name, entry)
		return true
	}, false)
	return err
}

// Mutate runs an arbitrary locked update (official callers that edit entries in place).
func (l LockFile) Mutate(f func(installed *pyval.Map) bool) error {
	_, err := l.st.update(func(d *pyval.Map) bool { return f(l.installed(d)) }, false)
	return err
}

// AppendAuditLog is official append_audit_log.
func AppendAuditLog(action, skill, source, trust, verdict, extra string) {
	defaultHub().AppendAuditLog(action, skill, source, trust, verdict, extra)
}

func (h ProfileHub) AppendAuditLog(action, skill, source, trust, verdict, extra string) {
	p := filepath.Join(h.Dir(), "audit.log")
	if isSymlink(p) {
		return
	}
	os.MkdirAll(filepath.Dir(p), 0o755)
	parts := []string{time.Now().UTC().Format("2006-01-02T15:04:05Z"), action, skill, source + ":" + trust, verdict}
	if extra != "" {
		parts = append(parts, extra)
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	f.WriteString(strings.Join(parts, " ") + "\n")
}

// PyResolve is pathlib.Path(p).expanduser().resolve() (non-strict): absolute, symlinks of the
// longest existing prefix resolved, the missing tail appended lexically.
func PyResolve(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(h, strings.TrimPrefix(p, "~"))
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	cur, tail := abs, ""
	for {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(r, tail)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs
		}
		tail = filepath.Join(filepath.Base(cur), tail)
		cur = parent
	}
}

// FindProjectRoot is official find_project_root() for the CLI surface: TERMINAL_CWD when it is
// an existing directory, else the process cwd.
func FindProjectRoot() string {
	start := ""
	if raw := strings.TrimSpace(os.Getenv("TERMINAL_CWD")); raw != "" {
		if st, err := os.Stat(raw); err == nil && st.IsDir() {
			start = raw
		}
	}
	if start == "" {
		wd, err := os.Getwd()
		if err != nil {
			return ""
		}
		start = wd
	}
	uh, _ := os.UserHomeDir()
	r := findProjectRoot(PyResolve(start), PyResolve(uh))
	return r
}

// CandidateProjectSkillsDirs is official _candidate_project_skills_dirs.
func CandidateProjectSkillsDirs(root string) []string {
	local := PyResolve(SkillsDir())
	var out []string
	for _, sub := range projectSkillsSubdirs {
		cand := filepath.Join(root, sub)
		if st, err := os.Stat(cand); err == nil && st.IsDir() {
			if r := PyResolve(cand); r != local {
				out = append(out, r)
			}
		}
	}
	return out
}
