package checkpoints

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type write struct {
	SHA  string  `json:"sha256"`
	Time float64 `json:"ts"`
}

func now() float64 { return float64(time.Now().UnixMicro()) / 1e6 }
func (s *store) ledger() map[string]write {
	out := map[string]write{}
	if !readJSON(filepath.Join(s.path, "ledgers", s.key+".json"), &out) || out == nil {
		return map[string]write{}
	}
	return out
}

// Record is called after the write succeeds, with the digest of what the
// agent wrote. Do not hash a later concurrent editor's bytes as an agent edit.
func (m *Manager) Record(path, sum string) {
	if m == nil || !m.Enabled || sum == "" {
		return
	}
	if sum == "receipt" {
		m.RecordResult(path, digest(canonical(path)))
		return
	}
	path = canonical(path)
	owner := m.WorkingDir(path)
	if owner == "" {
		return
	}
	if owner != m.Dir {
		New(m.Home, owner, true).Record(path, sum)
		return
	}
	_ = m.locked(false, func(s *store) error {
		data := s.ledger()
		data[path] = write{sum, now()}
		if len(data) > 2000 {
			keys := slices.SortedFunc(maps.Keys(data), func(a, b string) int {
				if data[a].Time < data[b].Time {
					return -1
				}
				if data[a].Time > data[b].Time {
					return 1
				}
				return strings.Compare(a, b)
			})
			for _, k := range keys[:len(keys)-2000] {
				delete(data, k)
			}
		}
		return putJSON(filepath.Join(s.path, "ledgers", s.key+".json"), data)
	})
}

// RecordResult stores the exact digest returned by a successful file tool.
// Receipt-time hashing cannot attribute a concurrent user edit to Hermes.
func (m *Manager) RecordResult(path, sum string) {
	if m == nil || !m.Enabled || sum == "" {
		return
	}
	path = canonical(path)
	owner := m.WorkingDir(path)
	if owner == "" {
		return
	}
	if owner != m.Dir {
		New(m.Home, owner, true).RecordResult(path, sum)
		return
	}
	_ = m.locked(false, func(s *store) error {
		data := s.ledger()
		data[path] = write{sum, now()}
		if len(data) > 2000 {
			keys := slices.SortedFunc(maps.Keys(data), func(a, b string) int {
				if data[a].Time < data[b].Time {
					return -1
				}
				if data[a].Time > data[b].Time {
					return 1
				}
				return strings.Compare(a, b)
			})
			for _, k := range keys[:len(data)-2000] {
				delete(data, k)
			}
		}
		return putJSON(filepath.Join(s.path, "ledgers", s.key+".json"), data)
	})
}

func safeName(name string) bool {
	if !filepath.IsLocal(name) || name == "." || name != filepath.Clean(name) || strings.ContainsRune(name, 0) {
		return false
	}
	for _, bit := range strings.Split(strings.ToLower(filepath.ToSlash(name)), "/") {
		switch bit {
		case ".git", ".hg", ".svn", ".ssh", ".aws", ".gnupg", ".hermes", ".codex", ".env", ".netrc", ".git-credentials":
			return false
		}
		if strings.HasPrefix(bit, ".env.") {
			return false
		}
	}
	return true
}

func (s *store) stage() (map[string]bool, error) {
	// Seed from the last checkpoint so modifications and deletions survive
	// staging. A fresh index would record every tracked path as newly added.
	if tip, e := s.line("rev-parse", "--verify", s.ref+"^{commit}"); e == nil {
		if _, e = s.line("read-tree", tip); e != nil {
			return nil, e
		}
	} else if _, e = s.line("read-tree", "--empty"); e != nil {
		return nil, e
	}
	names, e := s.git(nil, "ls-files", "--others", "--exclude-standard", "-z")
	if e != nil {
		return nil, e
	}
	large := map[string]bool{}
	tracked, e := s.git(nil, "ls-files", "--cached", "-z")
	if e != nil {
		return nil, e
	}
	var input strings.Builder
	seen := map[string]bool{}
	add := func(name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		input.WriteString(name)
		input.WriteByte(0)
	}
	for _, name := range strings.Split(tracked+"\x00"+names, "\x00") {
		if name == "" {
			continue
		}
		if len(seen) > 50000 {
			return nil, errors.New("checkpoint file limit exceeded")
		}
		if strings.HasSuffix(name, "/") {
			name = strings.TrimSuffix(name, "/")
		}
		if !safeName(name) {
			// Excludes changed since an older snapshot. Do not keep
			// staging a browser profile or secret captured previously.
			if _, err := s.gitEnv(withEnv(s.env, map[string]string{"GIT_LITERAL_PATHSPECS": "1"}), []byte(name+"\x00"), "update-index", "--force-remove", "-z", "--stdin"); err != nil {
				return nil, err
			}
			continue
		}
		path := filepath.Join(s.Dir, name)
		st, err := os.Lstat(path)
		if os.IsNotExist(err) {
			// The file was deleted. Git needs its tracked path to record
			// that deletion in the next snapshot.
			if _, exists := large[name]; !exists {
				add(name)
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		if !st.Mode().IsRegular() {
			if st.Mode()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("checkpoint path became a symlink: %s", name)
			}
			if st.IsDir() {
				// ls-files reports nested repositories with a trailing slash;
				// Git records the clean directory path as a gitlink.
				add(filepath.ToSlash(strings.TrimSuffix(name, "/")))
			}
			continue
		}
		if s.MaxFile > 0 && st.Size() > s.MaxFile {
			large[name] = true
			if _, err := s.gitEnv(withEnv(s.env, map[string]string{"GIT_LITERAL_PATHSPECS": "1"}), []byte(name+"\x00"), "update-index", "--force-remove", "-z", "--stdin"); err != nil {
				return nil, err
			}
			continue
		}
		add(name)
	}
	if input.Len() != 0 {
		_, e = s.gitEnv(withEnv(s.env, map[string]string{"GIT_LITERAL_PATHSPECS": "1"}), []byte(input.String()), "add", "--pathspec-from-file=-", "--pathspec-file-nul")
	}
	return large, e
}
func (s *store) take(reason string) (bool, error) {
	if _, err := s.stage(); err != nil {
		return false, err
	}
	return s.commitIndex(reason)
}

// prune applies both configured budgets after a published checkpoint. The
// pre-rollback snapshot stays available even when it exceeds either budget.
func (s *store) prune() error {
	if err := s.trim(s.ref, s.MaxSnapshots); err != nil {
		return err
	}
	_, err := s.dropOneRound(s.MaxTotal)
	return err
}

func withEnv(base map[string]string, extra map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(extra))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}
func (s *store) commitIndex(reason string) (bool, error) {
	tree, err := s.line("write-tree")
	if err != nil {
		return false, err
	}
	parent, _ := s.line("rev-parse", "--verify", s.ref+"^{commit}")
	args := []string{"commit-tree", tree}
	if parent != "" {
		previous, err := s.line("rev-parse", "--verify", parent+"^{tree}")
		if err != nil || previous == tree {
			return false, err
		}
		args = append(args, "-p", parent)
	} else {
		names, err := s.line("ls-files", "--cached", "-z")
		if err != nil || names == "" {
			return false, err
		}
	}
	at := now()
	args = append(args, "-m", fmt.Sprintf("%s\n\nHermes-Taken-At: %.6f", strings.Join(strings.Fields(reason), " "), at), "--no-gpg-sign")
	id, err := s.line(args...)
	if err != nil {
		return false, err
	}
	metaFile := filepath.Join(s.path, "projects", s.key+".json")
	meta := map[string]any{}
	if !readJSON(metaFile, &meta) || meta == nil {
		meta = map[string]any{}
	}
	if meta["created_at"] == nil {
		meta["created_at"] = at
	}
	meta["last_touch"], meta["workdir"] = at, s.Dir
	if err = putJSON(metaFile, meta); err != nil {
		return false, err
	}
	_, err = s.line("update-ref", s.ref, id, parent)
	return err == nil, err
}
func (m *Manager) Capture(reason string) (bool, error) {
	if m == nil || !m.Enabled {
		return false, nil
	}
	var created bool
	e := m.locked(true, func(s *store) error {
		var e error
		created, e = s.take(reason)
		if e == nil && created {
			e = s.prune()
		}
		return e
	})
	return created, e
}

// Ensure takes at most one snapshot per turn even when several file tools
// run in parallel. Each RunOneshot gets its own Manager.
func (m *Manager) Ensure(path, reason string) {
	if m == nil || !m.Enabled {
		return
	}
	path = canonical(path)
	owner := m.WorkingDir(path)
	if owner == "" {
		return
	}
	if owner != m.Dir {
		New(m.Home, owner, true).Ensure(path, reason)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.attempted {
		return
	}
	_, err := m.Capture(reason)
	m.attempted = err == nil
}
