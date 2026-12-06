package acp

import (
	"encoding/json"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// LoadSessionResult is official LoadSessionResponse after model_dump
// (by_alias, exclude_none, exclude_unset). There is no sessionId field.
// models stays omitted when official fallback_model_state would return None
// (empty model). _meta is omitted when official provenance cannot read a row.
type LoadSessionResult struct {
	Modes SessionModeState `json:"modes"`
	Meta  map[string]any   `json:"_meta,omitempty"`
}

type loadParams struct {
	SessionID string `json:"sessionId"`
	CWD       string `json:"cwd"`
}

func parseLoadParams(raw json.RawMessage) (sessionID, cwd string) {
	if len(raw) == 0 {
		return "", "."
	}
	var p loadParams
	if json.Unmarshal(raw, &p) != nil {
		return "", "."
	}
	cwd = strings.TrimSpace(p.CWD)
	if cwd == "" {
		cwd = "."
	}
	return strings.TrimSpace(p.SessionID), cwd
}

// loadSession is official SessionManager.update_cwd without an AIAgent:
// memory first, else restore a source=acp row from state.db. A missing id
// or non-acp source returns ok=false so the SDK 0.9.0 path can yield
// result={}. A persisted row gets official cwd / model_config.cwd writes
// and a local-only git metadata probe; empty in-memory probes stay ephemeral.
func (m *memory) loadSession(sessionID, cwd string) (LoadSessionResult, []sessionUpdateEvent, bool) {
	state, ok := m.getOrRestore(sessionID)
	if !ok {
		return LoadSessionResult{}, nil, false
	}
	m.mu.Lock()
	state.CWD = cwd
	m.sessions[sessionID] = state
	persisted := state.Persisted
	msgs := append([]store.Message(nil), state.Messages...)
	parent := state.ParentID
	kind := state.SessionKind
	depth := state.CompressionDepth
	root := state.RootID
	m.mu.Unlock()

	if persisted {
		persistLoadCWD(sessionID, cwd)
	}

	res := LoadSessionResult{Modes: SessionModes(state.Mode)}
	if persisted {
		res.Meta = provenanceMeta(sessionID, sessionID, root, parent, kind, depth)
	}
	return res, replayHistory(msgs), true
}

func persistLoadCWD(sessionID, cwd string) {
	if strings.TrimSpace(cwd) == "" {
		return
	}
	path := store.DefaultPath(homeDir())
	if !store.Exists(path) {
		return
	}
	db, err := store.Open(path)
	if err != nil {
		return
	}
	defer db.Close()
	_ = db.MergeSessionModelConfigCWD(sessionID, cwd)
	gen, ok, err := db.UpdateSessionCWD(sessionID, cwd, "", "", false)
	if err != nil || !ok {
		return
	}
	branch, root := localGitMeta(cwd)
	if branch == "" && root == "" {
		return
	}
	_, _ = db.PublishGitMetadata(sessionID, cwd, gen, branch, root)
}

func (m *memory) getOrRestore(sessionID string) (memSession, bool) {
	if sessionID == "" {
		return memSession{}, false
	}
	m.mu.Lock()
	if s, ok := m.sessions[sessionID]; ok {
		m.mu.Unlock()
		return s, true
	}
	m.mu.Unlock()

	s, ok := restoreACP(sessionID)
	if !ok {
		return memSession{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, found := m.sessions[sessionID]; found {
		return existing, true
	}
	if m.sessions == nil {
		m.sessions = map[string]memSession{}
	}
	m.sessions[sessionID] = s
	return s, true
}

func restoreACP(sessionID string) (memSession, bool) {
	path := store.DefaultPath(homeDir())
	if !store.Exists(path) {
		return memSession{}, false
	}
	// Official update_cwd / reopen write the row; open existing state.db
	// (Open is a no-create when the file already exists from the fixture).
	db, err := store.Open(path)
	if err != nil {
		return memSession{}, false
	}
	defer db.Close()
	row, ok, err := db.LookupSession(sessionID)
	if err != nil || !ok || row.Source != "acp" {
		// Official _restore: missing row or source != "acp" is not found.
		// local+created_source=acp stays listable but is not restored.
		return memSession{}, false
	}
	if row.EndedAt != nil {
		_ = db.ReopenSession(sessionID)
	}
	cwd := row.CWD
	if strings.TrimSpace(cwd) == "" {
		var meta map[string]any
		if row.ModelConfig != "" && json.Unmarshal([]byte(row.ModelConfig), &meta) == nil {
			if c, ok := meta["cwd"].(string); ok && strings.TrimSpace(c) != "" {
				cwd = c
			}
		}
	}
	if strings.TrimSpace(cwd) == "" {
		cwd = "."
	}
	msgs, err := db.ListDisplayMessages(sessionID)
	if err != nil {
		msgs = nil
	}
	root, kind, depth := lineage(db, sessionID, row.ParentID)
	return memSession{
		ID:               sessionID,
		CWD:              cwd,
		Title:            row.Title,
		History:          len(msgs),
		Messages:         msgs,
		Persisted:        true,
		ParentID:         row.ParentID,
		RootID:           root,
		SessionKind:      kind,
		CompressionDepth: depth,
		UpdatedAt:        row.StartedAt,
	}, true
}

func lineage(db *store.DB, id, parent string) (root, kind string, depth int) {
	root, kind, depth = id, "root", 0
	if parent == "" {
		return root, kind, depth
	}
	seen := map[string]struct{}{id: {}}
	cursor := parent
	isContinuation := false
	for i := 0; i < 100 && cursor != ""; i++ {
		if _, dup := seen[cursor]; dup {
			break
		}
		seen[cursor] = struct{}{}
		row, ok, err := db.LookupSession(cursor)
		if err != nil || !ok {
			break
		}
		root = cursor
		if row.EndReason == "compression" {
			depth++
			if cursor == parent {
				isContinuation = true
			}
		}
		cursor = row.ParentID
	}
	if isContinuation {
		kind = "continuation"
	}
	return root, kind, depth
}

func provenanceMeta(acpID, current, root, parent, kind string, depth int) map[string]any {
	if root == "" {
		root = current
	}
	if kind == "" {
		kind = "root"
	}
	prov := map[string]any{
		"acpSessionId":           acpID,
		"currentHermesSessionId": current,
		"rootHermesSessionId":    root,
		"sessionKind":            kind,
		"compressionDepth":       depth,
	}
	// Official dump exclude_none omits a null parentHermesSessionId.
	if parent != "" {
		prov["parentHermesSessionId"] = parent
	}
	return map[string]any{"hermes": map[string]any{"sessionProvenance": prov}}
}
