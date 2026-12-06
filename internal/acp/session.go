package acp

import (
	"encoding/json"
	"strings"
	"sync"

	"github.com/google/uuid"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// SessionMode is official acp.schema.SessionMode.
type SessionMode struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// SessionModeState is official acp.schema.SessionModeState.
type SessionModeState struct {
	CurrentModeID  string        `json:"currentModeId"`
	AvailableModes []SessionMode `json:"availableModes"`
}

// NewSessionResult is official NewSessionResponse after model_dump
// (by_alias, exclude_none, exclude_unset). models and _meta stay omitted
// when official would pass None (no configured model; no persisted row
// for provenance on an empty editor probe).
type NewSessionResult struct {
	SessionID string           `json:"sessionId"`
	Modes     SessionModeState `json:"modes"`
}

type memory struct {
	mu       sync.Mutex
	sessions map[string]memSession
}

// memSession is official SessionState without an AIAgent (no model dial).
type memSession struct {
	ID                string
	CWD               string
	Title             string
	History           int
	Messages          []store.Message
	Persisted         bool
	ParentID          string
	RootID            string
	SessionKind       string
	CompressionDepth  int
	UpdatedAt         float64
	Mode              string
	Model             string
	Provider          string
	Running           bool
	CommandOp         bool
	CancelRequested   bool
	CurrentPrompt     string
	InterruptedPrompt string
}

type newParams struct {
	CWD string `json:"cwd"`
}

func parseNewParams(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "."
	}
	var p newParams
	if json.Unmarshal(raw, &p) != nil {
		return "."
	}
	cwd := strings.TrimSpace(p.CWD)
	if cwd == "" {
		return "."
	}
	return cwd
}

func (m *memory) newSession(cwd string) NewSessionResult {
	id := uuid.NewString()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessions == nil {
		m.sessions = map[string]memSession{}
	}
	// Official _persist returns without create() when history is empty:
	// "Empty editor probes stay ephemeral." No state.db write.
	m.sessions[id] = memSession{ID: id, CWD: cwd, Mode: "default"}
	return NewSessionResult{SessionID: id, Modes: SessionModes("default")}
}

// DefaultSessionModes is official acp_adapter.modes (DEFAULT_MODE + MODES).
func DefaultSessionModes() SessionModeState {
	return SessionModeState{
		CurrentModeID: "default",
		AvailableModes: []SessionMode{
			{ID: "default", Name: "Default", Description: "Ask before edits."},
			{ID: "accept_edits", Name: "Accept Edits", Description: "Auto-allow workspace and temp-dir edits; still asks for sensitive paths."},
			{ID: "dont_ask", Name: "Don't Ask", Description: "Auto-allow file edits for this session except sensitive paths."},
		},
	}
}

func (m *memory) listable() []SessionInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []SessionInfo
	for _, s := range m.sessions {
		// Official list_sessions skips in-memory sessions with no history.
		if s.History <= 0 {
			continue
		}
		info := SessionInfo{SessionID: s.ID, CWD: s.CWD, Title: buildSessionTitle(s.Title, "", s.CWD)}
		if s.UpdatedAt != 0 {
			if formatted := formatUnixISO(s.UpdatedAt); formatted != "" {
				u := formatted
				info.UpdatedAt = &u
			}
		}
		out = append(out, info)
	}
	return out
}

func (m *memory) listSessions(cwd, cursor string) ListSessionsResult {
	return paginateSessions(appendMemThenCatalog(m.listable(), catalogACP(homeDir())), cwd, cursor)
}

func homeDir() string {
	return home.Dir()
}
