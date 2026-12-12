package checkpoints

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type Snapshot struct {
	Hash      string  `json:"hash"`
	Short     string  `json:"short_hash"`
	Timestamp string  `json:"timestamp"`
	Reason    string  `json:"reason"`
	Files     int     `json:"files_changed"`
	Added     int     `json:"insertions"`
	Removed   int     `json:"deletions"`
	Workdir   string  `json:"workdir,omitempty"`
	TakenAt   float64 `json:"-"`
}
type Diff struct{ Stat, Text, Baseline string }

var hashRE = regexp.MustCompile(`^[a-fA-F0-9]{4,64}$`)

func (s *store) list(stats bool) []Snapshot {
	history := []Snapshot{}
	raw, err := s.line("log", "-n", strconv.Itoa(s.MaxSnapshots), "--format=%H|%h|%aI|%(trailers:key=Hermes-Taken-At,valueonly,separator=)|%s", s.ref)
	if err != nil {
		return history
	}
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.SplitN(line, "|", 5)
		if len(fields) != 5 || !hashRE.MatchString(fields[0]) {
			continue
		}
		entry := Snapshot{Hash: fields[0], Short: fields[1], Timestamp: fields[2], Reason: fields[4]}
		entry.TakenAt, _ = strconv.ParseFloat(fields[3], 64)
		if stats {
			numstat, _ := s.line("diff", "--numstat", entry.Hash+"~1", entry.Hash)
			for _, line := range strings.Split(numstat, "\n") {
				cols := strings.SplitN(line, "\t", 3)
				if len(cols) == 3 {
					plus, _ := strconv.Atoi(cols[0])
					minus, _ := strconv.Atoi(cols[1])
					entry.Files++
					entry.Added += plus
					entry.Removed += minus
				}
			}
		}
		history = append(history, entry)
	}
	return history
}
func (m *Manager) List() []Snapshot {
	rows := []Snapshot{}
	_ = m.locked(false, func(s *store) error { rows = s.list(true); return nil })
	return rows
}
func (m *Manager) ListAll() []Snapshot {
	var rows []Snapshot
	dir := filepath.Join(m.Home, "checkpoints", "store", "projects")
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		var meta struct{ Workdir string }
		if !readJSON(filepath.Join(dir, entry.Name()), &meta) || !filepath.IsAbs(meta.Workdir) {
			continue
		}
		other := New(m.Home, meta.Workdir, true)
		for _, row := range other.List() {
			row.Workdir = other.Dir
			rows = append(rows, row)
		}
	}
	slices.SortStableFunc(rows, func(a, b Snapshot) int { return strings.Compare(b.Timestamp, a.Timestamp) })
	return rows
}

// TakenAt returns the precise snapshot time when the Hermes-Taken-At trailer
// exists. Older stores only have the Git author timestamp.
func (m *Manager) TakenAt(ref string) (float64, bool, error) {
	var snapshot Snapshot
	err := m.locked(false, func(s *store) error {
		row, err := resolve(s.list(false), ref)
		snapshot = row
		return err
	})
	return snapshot.TakenAt, snapshot.TakenAt > 0, err
}
func resolve(rows []Snapshot, ref string) (Snapshot, error) {
	ref = strings.TrimSpace(ref)
	if n, err := strconv.Atoi(ref); err == nil && n >= 0 && strings.Trim(ref, "0123456789") == "" {
		if n >= 1 && n <= len(rows) && ref[0] != '0' {
			return rows[n-1], nil
		}
		if len(ref) < 4 {
			return Snapshot{}, fmt.Errorf("Invalid checkpoint number. Use 1-%d.", len(rows))
		}
	}
	if !hashRE.MatchString(ref) {
		return Snapshot{}, errors.New("Invalid checkpoint hash")
	}
	var match Snapshot
	for _, row := range rows {
		if strings.HasPrefix(row.Hash, strings.ToLower(ref)) {
			if match.Hash != "" {
				return Snapshot{}, errors.New("Ambiguous checkpoint hash")
			}
			match = row
		}
	}
	if match.Hash == "" {
		return Snapshot{}, fmt.Errorf("Checkpoint '%s' not found", ref)
	}
	return match, nil
}
func (m *Manager) Diff(ref string) (Diff, error) {
	var result Diff
	err := m.locked(false, func(s *store) error {
		rows := s.list(false)
		if ref == "" {
			if len(rows) == 0 {
				return nil
			}
			ref = rows[len(rows)-1].Hash
		}
		snap, e := resolve(rows, ref)
		if e != nil {
			return e
		}
		if _, e = s.stage(); e != nil {
			return e
		}
		defer s.line("read-tree", s.ref)
		result.Baseline = snap.Hash
		result.Stat, e = s.line("diff", "--stat", snap.Hash, "--cached")
		if e != nil {
			return e
		}
		result.Text, e = s.line("diff", snap.Hash, "--cached")
		return e
	})
	return result, err
}
