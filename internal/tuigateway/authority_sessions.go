package tuigateway

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/approvals"
	"github.com/syntrofic/hermes-agent-go/internal/store"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
	"github.com/syntrofic/hermes-agent-go/internal/vault"
)

func (a *Authority) sessionOwner() store.GatewayOwner {
	return store.GatewayOwner{Profile: a.Profile, Principal: authorityPrincipal(), Instance: a.Instance, Epoch: a.Epoch}
}

func (c Conn) ownerAllows(method string, p map[string]any) bool {
	if c.OwnerCapabilities == nil {
		return true
	}
	capability := "session:read"
	switch method {
	case "runtime.describe":
		return true
	case "session.create", "kanban.run":
		capability = "session:create"
	case "session.mutate":
		capability = "session:control"
		if p["operation"] == "import" {
			capability = "session:create"
		}
	case "config.set", "shell.exec":
		capability = "session:control"
	case "clarify.lock":
		capability = "session:respond"
	case "prompt.resolve_unknown", "session.interrupt", "prompt.cancel":
		capability = "session:control"
	case "approval.respond":
		capability = "session:respond"
	case "prompt.submit", "image.attach_bytes":
		capability = "session:submit"
	}
	return c.OwnerCapabilities[capability]
}

func sessionOwnerError(id any, err error, result map[string]any) any {
	var refusedByStore *store.AuthorityRefusal
	if errors.As(err, &refusedByStore) {
		reason := refusedByStore.Reason
		if result != nil && (reason == "stale_generation" || reason == "revision_conflict") {
			return ErrData(id, 4001, reason, map[string]any{"reason": reason, "revision": result["revision"], "execution_generation": result["execution_generation"]})
		}
		return refused(id, reason, "")
	}
	if errors.Is(err, sql.ErrNoRows) {
		return refused(id, "not_found", "")
	}
	return refused(id, "storage_unavailable", "")
}

func ownerCounter(value any) (int64, bool) {
	switch n := value.(type) {
	case int:
		return int64(n), n >= 0
	case int64:
		return n, n >= 0
	case json.Number:
		v, err := n.Int64()
		return v, err == nil && v >= 0
	}
	return 0, false
}

func (a *Authority) pendingReceipts(rows []store.GatewayAdmission) []any {
	out := make([]any, 0, len(rows))
	for _, r := range rows {
		item := a.receipt(r)
		if r.Status == "queued" {
			item["execution_generation"] = nil
		}
		out = append(out, item)
	}
	return out
}

func (c Conn) ownerEdit(method string, id any, p map[string]any) any {
	a := c.Authority
	var peers []*ownerPeer
	var frame json.RawMessage
	a.mu.Lock()
	defer func() {
		a.mu.Unlock()
		if len(frame) > 0 {
			// The requesting socket holds its ordering mutex until the RPC
			// reply is sent. Publish asynchronously so that reply goes first.
			go broadcast(peers, frame)
		}
	}()
	if a.closing || a.ctx.Err() != nil {
		return refused(id, "gateway_draining", "")
	}
	key := strOrEmpty(p["session_id"])
	if strings.TrimSpace(key) == "" {
		return refused(id, "invalid_params", "session_id")
	}
	db, err := store.Open(store.DefaultPath(a.Profile))
	if err != nil {
		return refused(id, "storage_unavailable", "")
	}
	defer db.Close()
	s := a.sessions[key]
	o := a.sessionOwner()
	if method == "prompt.resolve_unknown" {
		if s == nil || s.viewers[c.peer] == "" {
			return refused(id, "not_attached", "session_id")
		}
		admission := strOrEmpty(p["admission_id"])
		if admission == "" {
			return refused(id, "invalid_params", "admission_id")
		}
		generation, ok := ownerCounter(p["execution_generation"])
		if !ok {
			return refused(id, "invalid_params", "execution_generation")
		}
		r, changed, err := db.ResolveUnknown(o, key, admission, generation)
		if err != nil {
			return sessionOwnerError(id, err, nil)
		}
		if changed {
			s.revision++
			_, pending, err := db.GatewaySessionSnapshot(o, store.Session{ID: key}, false)
			if err == nil {
				peers, frame = a.retain(s, r, "session.info", map[string]any{"session_id": key, "revision": s.revision, "pending": a.pendingReceipts(pending)})
			}
		}
		return OK(id, a.receipt(r))
	}
	expected, ok := ownerCounter(p["expected_revision"])
	if !ok {
		return refused(id, "invalid_params", "expected_revision")
	}
	mutation := store.GatewayMutation{SessionID: key, Operation: strOrEmpty(p["operation"]), RequestID: strOrEmpty(p["request_id"]), Revision: expected}
	if v, found := p["expected_generation"]; found && v != nil {
		generation, ok := ownerCounter(v)
		if !ok {
			return refused(id, "invalid_params", "expected_generation")
		}
		mutation.Generation = &generation
	}
	mutation.Payload, _ = p["payload"].(map[string]any)
	result, err := db.MutateGatewaySession(o, mutation)
	if err != nil {
		return sessionOwnerError(id, err, result)
	}
	if mutation.Operation == "delete" {
		var ids []string
		switch rows := result["deleted_ids"].(type) {
		case []string:
			ids = rows
		case []any:
			for _, raw := range rows {
				if v, ok := raw.(string); ok {
					ids = append(ids, v)
				}
			}
		}
		for _, key := range ids {
			previous := a.sessions[key]
			if previous == nil {
				continue
			}
			delete(a.sessions, key)
			liveMu.Lock()
			if liveByRuntime[key] == previous.live {
				delete(liveByRuntime, key)
			}
			if liveByKey[key] == previous.live {
				delete(liveByKey, key)
			}
			state := previous.live.ToolState
			profile := previous.live.ProfileHome
			liveMu.Unlock()
			approvals.ReleaseSession(profile, key)
			tools.ReleaseComputerUse(profile, key)
			vault.ReleaseProfileSession(profile, key)
			if state != nil {
				state.ReleaseProcesses()
			}
		}
		return OK(id, result)
	}
	if s != nil {
		rev, _ := ownerCounter(result["revision"])
		if rev > s.revision {
			s.revision = rev
			liveMu.Lock()
			if title, found := result["title"]; found {
				s.live.Title = strOrEmpty(title)
			}
			if v, ok := result["archived"].(bool); ok {
				s.live.Archived = v
			}
			if v, ok := result["hidden"].(bool); ok {
				s.live.Hidden = v
			}
			liveMu.Unlock()
			peers, frame = a.retain(s, store.GatewayAdmission{SessionID: key, Generation: s.generation}, "session.info", result)
		}
	}
	return OK(id, result)
}
