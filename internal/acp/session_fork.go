package acp

import (
	"io"
	"strings"

	"github.com/google/uuid"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// ForkSessionResult is official ForkSessionResponse after model_dump
// (by_alias, exclude_none, exclude_unset).
type ForkSessionResult struct {
	SessionID string            `json:"sessionId"`
	Modes     *SessionModeState `json:"modes,omitempty"`
}

func (s *stdioServer) handleFork(req rpcRequest, w io.Writer) error {
	sid, cwd := parseLoadParams(req.Params)
	if strings.TrimSpace(sid) == "" {
		return writeRPC(w, req.ID, nil, invalidParamsMissing(map[string]any{}, "sessionId"))
	}
	original, ok := s.mem.getOrRestore(sid)
	if !ok {
		// Official fork of unknown id returns sessionId "".
		return writeRPC(w, req.ID, ForkSessionResult{SessionID: ""}, nil)
	}
	newID := uuid.NewString()
	s.mem.mu.Lock()
	defer s.mem.mu.Unlock()
	if s.mem.sessions == nil {
		s.mem.sessions = map[string]memSession{}
	}
	msgs := append([]store.Message(nil), original.Messages...)
	child := memSession{
		ID:       newID,
		CWD:      cwd,
		Title:    original.Title,
		History:  len(msgs),
		Messages: msgs,
		ParentID: original.ID,
		RootID:   original.RootID,
		Mode:     original.Mode,
		Model:    original.Model,
		Provider: original.Provider,
	}
	if child.Mode == "" {
		child.Mode = "default"
	}
	if child.RootID == "" {
		child.RootID = original.ID
	}
	s.mem.sessions[newID] = child
	modes := SessionModes(child.Mode)
	return writeRPC(w, req.ID, ForkSessionResult{SessionID: newID, Modes: &modes}, nil)
}
