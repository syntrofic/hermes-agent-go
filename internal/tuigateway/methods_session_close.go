package tuigateway

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/approvals"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
	"github.com/syntrofic/hermes-agent-go/internal/vault"
)

// Official session.close + session.interrupt — live registry + missing-session paths.

func init() {
	Register("session.close", func(c Conn, rid any, params map[string]any) any {
		sid := strings.TrimSpace(strOrEmpty(params["session_id"]))
		if sid == "" {
			return OK(rid, map[string]any{"closed": false, "messages": []any{}})
		}
		liveMu.Lock()
		sess := liveByRuntime[sid]
		if sess == nil {
			sess = liveByKey[sid]
		}
		if sess == nil || sess.authoritative {
			liveMu.Unlock()
			return OK(rid, map[string]any{"closed": false, "messages": []any{}})
		}
		msgs := []any{}
		state, running := sess.ToolState, sess.Running
		profile, sessionKey := sess.ProfileHome, sess.SessionKey
		if sess.cancel != nil {
			sess.cancel()
		}
		delete(liveByRuntime, sess.RuntimeID)
		delete(liveByKey, sess.SessionKey)
		liveMu.Unlock()
		CancelServerRequests(sid, "", "session_closed")
		approvals.ReleaseSession(profile, sessionKey)
		vault.ReleaseProfileSession(profile, sessionKey)
		tools.ReleaseComputerUse(profile, sessionKey)
		if !running && state != nil {
			state.ReleaseProcesses()
		}
		return OK(rid, map[string]any{"closed": true, "messages": msgs})
	})

	Register("session.interrupt", func(c Conn, rid any, params map[string]any) any {
		sid := strings.TrimSpace(strOrEmpty(params["session_id"]))
		if sid == "" {
			return Err(rid, 4001, "session not found")
		}
		liveMu.Lock()
		defer liveMu.Unlock()
		sess := liveByRuntime[sid]
		if sess == nil || sess.authoritative {
			return Err(rid, 4001, "session not found")
		}
		if sess.cancel != nil {
			sess.cancel()
		}
		CancelServerRequests(sid, "", "interrupted")
		return OK(rid, map[string]any{"status": "interrupted"})
	})
}
