package tuigateway

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/approvals"
)

// approvalSession resolves a live runtime id with the same authority fence as
// other session methods. Stored-id recovery is deliberately response-only.
func approvalSession(c Conn, rid any, params map[string]any) (*liveSession, any) {
	sid := strings.TrimSpace(strOrEmpty(params["session_id"]))
	liveMu.Lock()
	session := liveByRuntime[sid]
	if session != nil {
		if session.authoritative && c.Authority == nil ||
			c.Authority != nil && c.Authority.Profile != "" && session.ProfileHome != c.Authority.Profile {
			session = nil
		}
	}
	liveMu.Unlock()
	if session == nil {
		return nil, Err(rid, 4001, "session not found")
	}
	return session, nil
}

// approvalResponseSession mirrors _approval_respond_session_fallback. A
// reconnect can mint a new runtime id while the original card stays pending.
func approvalResponseSession(c Conn, params map[string]any) *liveSession {
	requestID := strings.TrimSpace(strOrEmpty(params["request_id"]))
	if requestID != "" {
		liveMu.Lock()
		for _, session := range liveByRuntime {
			if session.authoritative && c.Authority == nil ||
				c.Authority != nil && c.Authority.Profile != "" && session.ProfileHome != c.Authority.Profile {
				continue
			}
			for _, pending := range approvals.List(session.ProfileHome, session.SessionKey) {
				if pending.RequestID == requestID {
					liveMu.Unlock()
					return session
				}
			}
		}
		liveMu.Unlock()
	}
	session := findLive(strings.TrimSpace(strOrEmpty(params["session_id"])))
	if session == nil || session.authoritative && c.Authority == nil ||
		c.Authority != nil && c.Authority.Profile != "" && session.ProfileHome != c.Authority.Profile {
		return nil
	}
	return session
}

func init() {
	Register("approval.pending", func(c Conn, rid any, params map[string]any) any {
		session, err := approvalSession(c, rid, params)
		if err != nil {
			return err
		}
		return OK(rid, map[string]any{"approvals": approvals.List(session.ProfileHome, session.SessionKey)})
	})
	Register("approval.received", func(c Conn, rid any, params map[string]any) any {
		session, err := approvalSession(c, rid, params)
		if err != nil {
			return err
		}
		requestID := strings.TrimSpace(strOrEmpty(params["request_id"]))
		if requestID == "" {
			return Err(rid, 4006, "request_id required")
		}
		return OK(rid, map[string]any{"acknowledged": approvals.Received(session.ProfileHome, session.SessionKey, requestID)})
	})
	Register("approval.respond", func(c Conn, rid any, params map[string]any) any {
		session, err := approvalSession(c, rid, params)
		if err != nil {
			if rpcErr, ok := err.(rpcResponse); !ok || rpcErr.Error == nil || rpcErr.Error.Code != 4001 {
				return err
			}
			session = approvalResponseSession(c, params)
			if session == nil {
				return err
			}
		}
		choice := "deny"
		if value, present := params["choice"]; present && value != nil {
			choice = strings.ToLower(strings.TrimSpace(strOrEmpty(value)))
		}
		resolved := approvals.Resolve(session.ProfileHome, session.SessionKey, choice,
			strings.TrimSpace(strOrEmpty(params["request_id"])), boolParam(params["all"]), strOrEmpty(params["reason"]))
		return OK(rid, map[string]any{"resolved": resolved})
	})
}

func boolParam(value any) bool {
	boolean, _ := value.(bool)
	return boolean
}

func approvalsForSession(session *liveSession) []approvals.Snapshot {
	if session == nil {
		return nil
	}
	return approvals.List(session.ProfileHome, session.SessionKey)
}
