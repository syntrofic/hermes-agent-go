package acp

import (
	"io"
	"strings"
)

// KnownMode reports whether id is an official acp_adapter.modes.MODES key.
func KnownMode(id string) bool {
	switch id {
	case "default", "accept_edits", "dont_ask":
		return true
	default:
		return false
	}
}

// NormalizeMode is official set_session_mode: unknown or empty ids fall back
// to DEFAULT_MODE rather than erroring.
func NormalizeMode(modeID string) string {
	id := strings.TrimSpace(modeID)
	if !KnownMode(id) {
		return "default"
	}
	return id
}

// SessionModes is official _session_modes typography for the given current id.
func SessionModes(current string) SessionModeState {
	modes := DefaultSessionModes()
	modes.CurrentModeID = NormalizeMode(current)
	return modes
}

func (s *stdioServer) handleSetMode(req rpcRequest, w io.Writer) error {
	params, errObj := parseParamsObject(req.Params)
	if errObj != nil {
		return writeRPC(w, req.ID, nil, errObj)
	}
	if miss := missingFields(params, "modeId", "sessionId"); len(miss) > 0 {
		return writeRPC(w, req.ID, nil, invalidParamsMissing(params, miss...))
	}
	modeID, _, modeStr := stringField(params, "modeId")
	sessionID, _, sidStr := stringField(params, "sessionId")
	if !modeStr || !sidStr {
		miss := make([]string, 0, 2)
		if !modeStr {
			miss = append(miss, "modeId")
		}
		if !sidStr {
			miss = append(miss, "sessionId")
		}
		return writeRPC(w, req.ID, nil, invalidParamsMissing(params, miss...))
	}
	s.mem.setMode(sessionID, modeID)
	return writeRPC(w, req.ID, emptyResult, nil)
}

func (m *memory) setMode(sessionID, modeID string) bool {
	state, ok := m.getOrRestore(sessionID)
	if !ok {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	state.Mode = NormalizeMode(modeID)
	m.sessions[sessionID] = state
	return true
}
