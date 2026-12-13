package tools

import (
	"fmt"
	"os"
	"strings"
	"sync"
)

// SessionState is shared across tool calls in one loop (baselines + terminal cwd).
type SessionState struct {
	mu            sync.Mutex
	baselines     map[string]fileBaseline
	TermCWD       string
	TermEnv       []string // persisted exported vars (KEY=VAL); never printed
	dedup         map[dedupKey]dedupRec
	searchCounts  map[string]int
	procs         map[string]*bgProc
	processParent *SessionState
	parentOwner   string
	handoffs      int
	processFinite bool
	Todos         *TodoStore
	onboarding    *OnboardingRunStore
}

type fileBaseline struct {
	Full       bool
	BlindPatch bool
	Size       int64
	MtimeUnix  int64
	Sum        string
}

// NewSessionState returns an empty shared state for one agent turn.
func NewSessionState() *SessionState {
	return &SessionState{baselines: map[string]fileBaseline{}, dedup: map[dedupKey]dedupRec{}, searchCounts: map[string]int{}, procs: map[string]*bgProc{}}
}

func (e *Env) state() *SessionState {
	if e.State == nil {
		e.State = NewSessionState()
	}
	return e.State
}

// YoloEnabled is official --yolo / HERMES_YOLO_MODE (not used for protected or hardline).
func (e Env) YoloEnabled() bool {
	if e.Yolo {
		return true
	}
	v := strings.TrimSpace(strings.ToLower(os.Getenv("HERMES_YOLO_MODE")))
	switch v {
	case "", "0", "false", "no", "off":
		return false
	default:
		return true
	}
}

func (s *SessionState) recordFull(resolved string, size, mtime int64, sum string) {
	if s == nil || resolved == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.baselines == nil {
		s.baselines = map[string]fileBaseline{}
	}
	s.baselines[resolved] = fileBaseline{Full: true, Size: size, MtimeUnix: mtime, Sum: sum}
}

func (s *SessionState) recordBlindPatch(resolved string) {
	if s == nil || resolved == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.baselines == nil {
		s.baselines = map[string]fileBaseline{}
	}
	cur, ok := s.baselines[resolved]
	if ok && cur.Full {
		return
	}
	s.baselines[resolved] = fileBaseline{BlindPatch: true}
}

func (s *SessionState) staleOverwriteReason(resolved, display string, size, mtime int64, sum string, exists bool) string {
	if s == nil || !exists {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.baselines[resolved]
	if ok && cur.Full {
		if cur.Sum != "" && (cur.Sum != sum || cur.Size != size || cur.MtimeUnix != mtime) {
			p := display
			if p == "" {
				p = resolved
			}
			return p + " was modified since you last read it (external edit or " +
				"concurrent agent). Re-read the file before writing."
		}
		return ""
	}
	if ok && cur.BlindPatch {
		return "Your patch changed this file without a full view of its current content. Read the current file " +
			"in full before a whole-file overwrite, or continue with targeted patches."
	}
	return resolved + " exists but this task has not seen its full current content " +
		"(never read, patched without a prior full read, or only a redacted/partial view). Read the " +
		"file — every page of it, if it needs offset/limit — or use patch for a " +
		"targeted edit; a stale conversation copy must not overwrite the current " +
		"disk content."
}

func fileInfoSum(path string) (size, mtime int64, sum string, exists bool, err error) {
	st, e := os.Lstat(path)
	if e != nil {
		if os.IsNotExist(e) {
			return 0, 0, "", false, nil
		}
		return 0, 0, "", false, e
	}
	if st.Mode()&os.ModeSymlink != 0 {
		st2, e2 := os.Stat(path)
		if e2 != nil {
			if os.IsNotExist(e2) {
				return 0, 0, "", false, nil
			}
			return 0, 0, "", false, e2
		}
		st = st2
	}
	if !st.Mode().IsRegular() {
		return st.Size(), st.ModTime().UnixNano(), "", true, nil
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return 0, 0, "", true, e
	}
	return int64(len(b)), st.ModTime().UnixNano(), sha256Hex(b), true, nil
}

type dedupKey struct {
	Path          string
	Offset, Limit int
}

type dedupRec struct {
	Version string
	Hits    int
	Served  bool
}

func fileVersion(size, mtime int64, sum string) string {
	return fmt.Sprintf("%d:%d:%s", size, mtime, sum)
}

func (s *SessionState) checkDedup(resolved string, offset, limit int, version string) (stubHits int, repeat bool) {
	if s == nil || resolved == "" {
		return 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dedup == nil {
		s.dedup = map[dedupKey]dedupRec{}
	}
	k := dedupKey{Path: resolved, Offset: offset, Limit: limit}
	rec, ok := s.dedup[k]
	if !ok || !rec.Served || rec.Version != version || version == "" {
		return 0, false
	}
	rec.Hits++
	s.dedup[k] = rec
	return rec.Hits, true
}

func (s *SessionState) markReadServed(resolved string, offset, limit int, version string) {
	if s == nil || resolved == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dedup == nil {
		s.dedup = map[dedupKey]dedupRec{}
	}
	k := dedupKey{Path: resolved, Offset: offset, Limit: limit}
	s.dedup[k] = dedupRec{Version: version, Served: true, Hits: 0}
}

func (s *SessionState) bumpSearch(key string) int {
	if s == nil {
		return 1
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.searchCounts == nil {
		s.searchCounts = map[string]int{}
	}
	s.searchCounts[key]++
	return s.searchCounts[key]
}

// WorkingDirectory returns the last completed terminal command's directory.
func (s *SessionState) WorkingDirectory() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.TermCWD
}
