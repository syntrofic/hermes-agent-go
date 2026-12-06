package acp

import (
	"io"
	"strings"
)

// ResumeSessionResult matches official ResumeSessionResponse after model_dump
// (by_alias, exclude_none, exclude_unset): modes always; models/_meta omitted
// when official would leave them unset. There is no sessionId field in ACP 0.9.0.
type ResumeSessionResult = LoadSessionResult

func (s *stdioServer) handleResume(req rpcRequest, w io.Writer) error {
	sid, cwd := parseLoadParams(req.Params)
	if strings.TrimSpace(sid) == "" {
		return writeRPC(w, req.ID, nil, invalidParamsMissing(map[string]any{}, "sessionId"))
	}
	result, updates, ok := s.mem.loadSession(sid, cwd)
	if !ok {
		// Official resume_session: missing id creates a new session.
		created := s.mem.newSession(cwd)
		result = ResumeSessionResult{Modes: created.Modes}
		return writeRPC(w, req.ID, result, nil)
	}
	for _, u := range updates {
		if err := writeNotify(w, "session/update", sessionUpdateParams{SessionID: sid, Update: u}); err != nil {
			return err
		}
	}
	return writeRPC(w, req.ID, result, nil)
}
