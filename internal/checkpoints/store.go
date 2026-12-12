// Package checkpoints manages the native v2 checkpoint store. Each project
// uses its own Git ref and index. The user's repository, HEAD and index are
// never the destination for a checkpoint operation.
package checkpoints

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

//go:embed exclude
var exclude string

type Manager struct {
	Enabled           bool
	Home, Dir         string
	MaxSnapshots      int
	MaxFile, MaxTotal int64
	mu                sync.Mutex
	attempted         bool
	roots             sync.Map
}
type store struct {
	*Manager
	path, key, ref string
	env            map[string]string
}

// FileDigest streams a regular file without following a symlink.
func FileDigest(path string) string { return digest(canonical(path)) }

func canonical(path string) string {
	if path == "" {
		return ""
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}
func New(home, dir string, enable bool) *Manager {
	m := &Manager{Home: canonical(home), Dir: canonical(dir), MaxSnapshots: 20, MaxFile: 10 << 20, MaxTotal: 500 << 20}
	if cfg, e := config.LoadUser(filepath.Join(home, "config.yaml")); e == nil && cfg != nil {
		switch section := cfg.M["checkpoints"].(type) {
		case bool:
			m.Enabled = section
		case *pyval.Map:
			m.Enabled, _ = section.M["enabled"].(bool)
			for name, v := range section.M {
				n, e := strconv.ParseInt(strings.TrimSpace(pyval.Str(v)), 10, 32)
				if e != nil || n < 0 {
					continue
				}
				switch name {
				case "max_snapshots":
					m.MaxSnapshots = max(1, int(n))
				case "max_file_size_mb":
					m.MaxFile = n << 20
				case "max_total_size_mb":
					m.MaxTotal = n << 20
				}
			}
		}
	}
	if v, ok := os.LookupEnv("HERMES_TUI_CHECKPOINTS"); ok {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "yes", "on":
			m.Enabled = true
		default:
			m.Enabled = false
		}
	}
	if enable {
		m.Enabled = true
	}
	return m
}
func within(dir, path string) bool {
	if dir == "" || path == "" {
		return false
	}
	rel, e := filepath.Rel(dir, path)
	return e == nil && filepath.IsLocal(rel)
}
func (m *Manager) safeDir() bool {
	if m.Home == "" || m.Dir == "" || m.Dir == "/" || within(m.Dir, canonical(os.Getenv("HOME"))) || within(m.Dir, m.Home) || within(filepath.Join(m.Home, "checkpoints"), m.Dir) {
		return false
	}
	st, err := os.Lstat(m.Dir)
	return err == nil && st.IsDir()
}

// WorkingDir resolves a file or directory to the nearest registered project,
// then to the nearest project-marker ancestor. The writer and reader use the
// same resolution so an absolute write outside Cwd still gets a ledger entry.
func (m *Manager) WorkingDir(path string) string {
	if m == nil {
		return ""
	}
	candidate := canonical(path)
	if candidate == "" {
		return ""
	}
	if st, err := os.Stat(candidate); err != nil || !st.IsDir() {
		candidate = filepath.Dir(candidate)
	}
	best := ""
	m.roots.Range(func(key, _ any) bool {
		root := key.(string)
		if within(root, candidate) && len(root) > len(best) {
			best = root
		}
		return true
	})
	if best != "" {
		return best
	}
	for _, name := range []string{".git", "pyproject.toml", "package.json", "Cargo.toml", "go.mod", "Makefile", "pom.xml", ".hg", "Gemfile"} {
		if _, err := os.Lstat(filepath.Join(candidate, name)); err == nil {
			return candidate
		}
	}
	if parent := filepath.Dir(candidate); parent != candidate {
		return New(m.Home, candidate, true).WorkingDir(parent)
	}
	return candidate
}
func (m *Manager) locked(create bool, fn func(*store) error) error {
	if !m.safeDir() {
		return errors.New("checkpoint directory is unavailable or too broad")
	}
	if create {
		if e := os.MkdirAll(m.Home, 0700); e != nil {
			return e
		}
	}
	lock, e := os.OpenFile(filepath.Join(m.Home, ".checkpoints.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return e
	}
	defer lock.Close()
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); e != nil {
		return e
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(m.Dir)))[:16]
	s := &store{Manager: m, key: id, ref: "refs/hermes/" + id, path: filepath.Join(m.Home, "checkpoints", "store")}
	m.roots.Store(m.Dir, struct{}{})
	for _, path := range []string{filepath.Dir(s.path), s.path} {
		if st, err := os.Lstat(path); err == nil && !st.IsDir() {
			return errors.New("unsafe checkpoint store path")
		}
	}
	s.env = proc.NoninteractiveGitEnv(proc.BuildSubprocessEnv(nil, proc.BuildOptions{}))
	s.env["GIT_ALLOW_PROTOCOL"] = ""
	s.env["GIT_NO_REPLACE_OBJECTS"] = "1"
	s.env["GIT_NO_LAZY_FETCH"] = "1"
	s.env["GIT_LITERAL_PATHSPECS"] = "1"
	s.env["GIT_AUTHOR_NAME"], s.env["GIT_COMMITTER_NAME"] = "Hermes", "Hermes"
	s.env["GIT_AUTHOR_EMAIL"], s.env["GIT_COMMITTER_EMAIL"] = "hermes@localhost", "hermes@localhost"
	if st, err := os.Lstat(filepath.Join(s.path, "HEAD")); os.IsNotExist(err) && create {
		if err = os.MkdirAll(s.path, 0700); err != nil {
			return err
		}
		if _, err = s.git(nil, "init", "--bare", "--template=", s.path); err != nil {
			return err
		}
	} else if err != nil || !st.Mode().IsRegular() {
		return errors.New("No checkpoints exist for this directory")
	}
	for _, name := range []string{"indexes", "projects", "ledgers", "info", "objects", "refs"} {
		path := filepath.Join(s.path, name)
		if create {
			if e = os.MkdirAll(path, 0700); e != nil {
				return e
			}
		}
		if st, err := os.Lstat(path); err == nil && !st.IsDir() {
			return errors.New("unsafe checkpoint directory")
		}
	}
	s.env["GIT_DIR"], s.env["GIT_WORK_TREE"] = s.path, m.Dir
	s.env["GIT_INDEX_FILE"] = filepath.Join(s.path, "indexes", id)
	if st, err := os.Lstat(s.env["GIT_INDEX_FILE"]); err == nil && !st.Mode().IsRegular() {
		return errors.New("invalid checkpoint index")
	}
	if create {
		if err := atomicFile(filepath.Join(s.path, "info", "exclude"), []byte(exclude)); err != nil {
			return err
		}
	}
	return fn(s)
}
func atomicFile(path string, data []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".checkpoint-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(data)
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
func (s *store) git(input []byte, args ...string) (string, error) {
	return s.gitEnv(s.env, input, args...)
}

func (s *store) gitEnv(env map[string]string, input []byte, args ...string) (string, error) {
	r := proc.Run(context.Background(), proc.Cmd{Dir: s.Dir, Env: proc.EnvList(env), Argv: append([]string{"git"}, proc.HardenGitArgv(args)...), Stdin: input, Timeout: 30 * time.Second, MaxOutput: 64 << 20})
	if r.Err != nil {
		return "", r.Err
	}
	if r.Truncated || r.TimedOut {
		return "", errors.New("checkpoint Git operation exceeded resource limit")
	}
	if r.ExitCode != 0 {
		return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(r.Stderr)))
	}
	return string(r.Stdout), nil
}
func (s *store) line(args ...string) (string, error) {
	out, err := s.git(nil, args...)
	return strings.TrimSpace(out), err
}
func readJSON(path string, dst any) bool {
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Size() > 16<<20 {
		return false
	}
	raw, e := os.ReadFile(path)
	return e == nil && json.Unmarshal(raw, dst) == nil
}
func putJSON(path string, v any) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	return atomicFile(path, append(b, '\n'))
}
func digest(path string) string {
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return ""
	}
	defer f.Close()
	if st, e := f.Stat(); e != nil || !st.Mode().IsRegular() {
		return ""
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}
