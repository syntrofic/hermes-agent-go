// Package sessionreg is the shared in-memory session registry for ACP and the
// TUI gateway (lane 08, D-08-002). Official: tui_gateway.server._sessions and
// acp_adapter.session.SessionManager.
//
// ACP session/prompt and every TUI session.* / prompt.* / subagent.* method
// looks sessions up here. The agent turn itself runs through internal/agent;
// other api_modes come from lane 01.
package sessionreg

import (
	"sync"
	"time"
)

// Session is one live chat session.
type Session struct {
	ID           string
	Title        string
	ProfileHome  string // HERMES_HOME for this session (profile overlay)
	WorkDir      string
	Model        string
	Provider     string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	Archived     bool
	Hidden       bool
	Closed       bool
	ParentID     string // branch/fork parent, empty for root
	Generation   int64  // bumps on each accepted turn / interrupt
	TransportKey string // opaque transport identity that owns the session
	Meta         map[string]any
}

// Registry is the process-wide live session table.
type Registry struct {
	mu   sync.RWMutex
	byID map[string]*Session
}

// New returns an empty registry.
func New() *Registry {
	return &Registry{byID: map[string]*Session{}}
}

// Default is the process singleton used by stdio / WS until a Conn overrides it.
var Default = New()

// Put inserts or replaces s (keyed by s.ID). Returns the previous value, if any.
func (r *Registry) Put(s *Session) *Session {
	r.mu.Lock()
	defer r.mu.Unlock()
	prev := r.byID[s.ID]
	r.byID[s.ID] = s
	return prev
}

// Get returns the session for id, or nil.
func (r *Registry) Get(id string) *Session {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.byID[id]
}

// Delete removes id. Returns the removed session, or nil.
func (r *Registry) Delete(id string) *Session {
	r.mu.Lock()
	defer r.mu.Unlock()
	prev := r.byID[id]
	delete(r.byID, id)
	return prev
}

// List returns a snapshot of every live session (order undefined).
func (r *Registry) List() []*Session {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*Session, 0, len(r.byID))
	for _, s := range r.byID {
		out = append(out, s)
	}
	return out
}

// OwnedBy returns s when id exists and its TransportKey matches owner (empty
// owner matches only sessions with an empty TransportKey). Official ownership
// is transport-membership; this is the first cut until Conn carries a real
// transport identity.
func (r *Registry) OwnedBy(id, owner string) *Session {
	s := r.Get(id)
	if s == nil || s.TransportKey != owner {
		return nil
	}
	return s
}
