package tuigateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/connectors"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
	"github.com/syntrofic/hermes-agent-go/internal/toolsets"
)

func init() {
	Register("connectors.list", connectorRPC("list"))
	Register("connectors.connect", connectorRPC("connect"))
	Register("connectors.operation.status", connectorOperationRPC("status"))
	Register("connectors.operation.wake", connectorOperationRPC("wake"))
	Register("connection.respond", connectorRespond)
	Register("connectors.accounts", connectorAccountRPC("accounts"))
	Register("connectors.accounts.rename", connectorAccountRPC("rename"))
	Register("connectors.accounts.remove", connectorAccountRPC("remove"))
	Register("connectors.catalog", connectorAccountRPC("catalog"))
	Register("connectors.policy.get", connectorAccountRPC("policy.get"))
	Register("connectors.policy.set", connectorAccountRPC("policy.set"))
	Register("connectors.tools", connectorAccountRPC("tools"))
}

func connectorError(id any, code int, reason, message string) any {
	return ErrData(id, code, message, map[string]any{"reason": reason})
}

func connectorFailure(id any, err error) any {
	if errors.Is(err, connectors.ErrNoAuth) {
		return connectorError(id, 4032, "NEEDS_NOUS_AUTH", "Sign in to use connectors.")
	}
	var failure *connectors.Error
	if errors.As(err, &failure) {
		switch {
		case failure.Status == 401 || failure.Code == "invalid_token" || failure.Code == "INVALID_TOKEN" || failure.Code == "NO_TOKEN":
			return connectorError(id, 4032, "NEEDS_NOUS_AUTH", "Sign in to use connectors.")
		case failure.Code == "no_access", failure.Code == "ORG_ACCESS_DENIED":
			return connectorError(id, 4030, "ORG_ACCESS_DENIED", "This account cannot manage connectors for this organization.")
		case failure.Status == 403, failure.Code == "forbidden":
			return connectorError(id, 4030, "FORBIDDEN_SCOPE", "Connector access is not permitted for this account.")
		case failure.Code == "connector_not_found":
			return connectorError(id, 4041, "CONNECTOR_NOT_FOUND", "Connector not found.")
		case failure.Code == "connection_not_found":
			return connectorError(id, 4041, "CONNECTION_NOT_FOUND", "Connector account not found.")
		case failure.Status == 409, failure.Code == "alias_taken":
			return connectorError(id, 4090, "ALIAS_TAKEN", "That name is already used.")
		case failure.Code == "policy_changed":
			return connectorError(id, 4090, "POLICY_CONFLICT", "Connector policy changed. Refresh and try again.")
		case failure.Code == "org_required":
			return connectorError(id, 4090, "ORG_REQUIRED", "Select an organization to manage connector rules.")
		case failure.Code == "invalid_connector_policy":
			return connectorError(id, 4000, "INVALID_POLICY", "Connector policy change is invalid.")
		}
	}
	return connectorError(id, 5034, "CONNECTOR_REQUEST_FAILED", "Connector request failed. Try again explicitly.")
}

func connectorProfile(c Conn, id any, p map[string]any) (string, string, any) {
	profile := strings.TrimSpace(strOrEmpty(p["profile"]))
	if c.Authority != nil {
		if profile != "" && profile != "default" && profile != c.Authority.Profile {
			return "", "", refused(id, "profile_mismatch", "profile")
		}
		return c.Authority.Profile, "", nil
	}
	dir, ok := projectHome(profile)
	if !ok {
		return "", "", Err(id, 4064, fmt.Sprintf("profile '%s' not found", profile))
	}
	root := filepath.Dir(filepath.Dir(dir))
	if profile == "" || profile == "default" {
		root = dir
	}
	return dir, root, nil
}

func connectorClient(c Conn, id any, p map[string]any) (*connectors.Client, string, string, any) {
	dir, root, bad := connectorProfile(c, id, p)
	if bad != nil {
		return nil, "", "", bad
	}
	ctx := context.Background()
	if c.transport != nil {
		ctx = c.transport.ctx
	}
	client, err := connectors.NewClient(ctx, dir, root)
	if err != nil {
		return nil, dir, root, connectorError(id, 4031, "CONNECTORS_UNAVAILABLE", "Connectors are not available.")
	}
	return client, dir, root, nil
}

func connectorOwner(c Conn, id any, p map[string]any, dir string) (connectors.Owner, string, any) {
	owner, ok := p["owner"].(map[string]any)
	if !ok || (strOrEmpty(owner["type"]) != "account" && strOrEmpty(owner["type"]) != "session") {
		return connectors.Owner{}, "", connectorError(id, 4000, "INVALID_PARAMS", "Connector parameters are invalid.")
	}
	if strOrEmpty(owner["type"]) == "session" {
		for key := range owner {
			if key != "type" && key != "session_id" {
				return connectors.Owner{}, "", connectorError(id, 4000, "INVALID_PARAMS", "Connector parameters are invalid.")
			}
		}
		sid := strOrEmpty(owner["session_id"])
		liveMu.Lock()
		session := liveByRuntime[sid]
		owned := session != nil && c.transport != nil && !session.authoritative
		if owned {
			_, owned = session.transports[c.transport]
		}
		if owned {
			owned = session.ProfileHome == dir || session.ProfileHome == ""
		}
		var sessionKey string
		if owned {
			sessionKey = session.SessionKey
		}
		liveMu.Unlock()
		if !owned {
			return connectors.Owner{}, "", connectorError(id, 4001, "NOT_OWNER", "session not found or not owned by this transport")
		}
		return connectors.Owner{Type: "session", SessionID: sid}, sessionKey, nil
	}
	for key := range owner {
		if key != "type" {
			return connectors.Owner{}, "", connectorError(id, 4000, "INVALID_PARAMS", "Connector parameters are invalid.")
		}
	}
	return connectors.Owner{Type: "account"}, "", nil
}

func connectorRPC(action string) Handler {
	return func(c Conn, id any, p map[string]any) any {
		allowed := []string{"profile", "owner"}
		if action == "connect" {
			allowed = append(allowed, "connectors", "reconnect", "alias", "connection_id")
		}
		if bad := RejectExtra(id, "connectors."+action, p, allowed...); bad != nil {
			return bad
		}
		client, dir, _, bad := connectorClient(c, id, p)
		if bad != nil {
			if action == "list" && dir != "" {
				return OK(id, map[string]any{"available": false, "connectors": []any{}})
			}
			return bad
		}
		owner, sessionKey, bad := connectorOwner(c, id, p, dir)
		if bad != nil {
			return bad
		}
		if owner.Type == "session" {
			if !connectorToolsetEnabled(dir) {
				if action == "list" {
					return OK(id, map[string]any{"available": false, "connectors": []any{}})
				}
				return connectorError(id, 4031, "CONNECTORS_UNAVAILABLE", "Connectors are not available in this session.")
			}
		} else if action == "list" && !client.HasToken() {
			return OK(id, map[string]any{"available": true, "connectors": []any{}})
		}
		if action == "list" {
			rows, err := client.ListConnectors()
			if err != nil {
				return connectorFailure(id, err)
			}
			out := make([]any, 0, len(rows))
			for _, row := range rows {
				if row.StatusReason != nil {
					*row.StatusReason = redact.Force(*row.StatusReason)
				}
				out = append(out, row)
			}
			return OK(id, map[string]any{"available": true, "connectors": out})
		}
		rawNames, ok := p["connectors"].([]any)
		if !ok || len(rawNames) == 0 {
			return connectorError(id, 4000, "INVALID_PARAMS", "Connector parameters are invalid.")
		}
		names := make([]string, 0, len(rawNames))
		for _, raw := range rawNames {
			name, ok := raw.(string)
			if !ok || !connectors.SlugRe.MatchString(name) {
				return connectorError(id, 4000, "INVALID_PARAMS", "Connector parameters are invalid.")
			}
			names = append(names, name)
		}
		reconnect := false
		if raw, present := p["reconnect"]; present {
			var ok bool
			reconnect, ok = raw.(bool)
			if !ok {
				return connectorError(id, 4000, "INVALID_PARAMS", "Connector parameters are invalid.")
			}
		}
		alias := ""
		if raw, present := p["alias"]; present && raw != nil {
			value, ok := raw.(string)
			if !ok || !connectors.AliasRe.MatchString(value) {
				return connectorError(id, 4000, "INVALID_PARAMS", "Connector parameters are invalid.")
			}
			alias = value
		}
		repairID := ""
		if raw, present := p["connection_id"]; present && raw != nil {
			value, ok := raw.(string)
			if !ok || value == "" || !reconnect || alias != "" || len(names) != 1 {
				return connectorError(id, 4000, "INVALID_PARAMS", "Connector parameters are invalid.")
			}
			repairID = value
		}
		if alias != "" && len(names) != 1 {
			return connectorError(id, 4000, "INVALID_PARAMS", "Connector parameters are invalid.")
		}
		if owner.Type == "session" {
			if existing := connectors.Current(dir, sessionKey); existing != nil {
				if !reconnect {
					return connectorsReissue(c, id, existing, client, names, alias, repairID, "card_retry")
				}
				if (alias != "" || repairID != "") && !connectorTargetMatches(existing, names, alias, repairID) {
					return connectorError(id, 4004, "UNKNOWN_TARGET", "No such target on the open operation.")
				}
				return connectorsReissue(c, id, existing, client, names, "", "", "card_retry")
			}
		} else {
			if existing := connectors.FindMatching(dir, names, alias, repairID); existing != nil {
				if existing.Prepared() {
					return OK(id, connectorUIPayload(existing.Snapshot()))
				}
				select {
				case <-existing.PrepareDone():
				case <-time.After(31 * time.Second):
				}
				if !existing.Prepared() {
					return connectorFailure(id, connectors.ErrUnavailable)
				}
				return OK(id, connectorUIPayload(existing.Snapshot()))
			}
		}
		if err := client.Authorize(true); err != nil {
			return connectorFailure(id, err)
		}
		targets := make([]*connectors.Target, 0, len(names))
		for _, name := range names {
			action := "connect"
			if reconnect {
				action = "reconnect"
			}
			targets = append(targets, &connectors.Target{Name: name, Kind: "connector", Action: action, State: "pending", Alias: alias, ConnectionID: repairID})
		}
		key := sessionKey
		if owner.Type == "account" {
			key = fmt.Sprintf("account:%s", randomConnectorID())
		}
		operation := connectors.NewOperation(dir, key, owner, targets, timeNowConnector())
		operation.OnChange(connectorUpdateHook(c, operation))
		opened, err := connectors.Open(operation)
		if err != nil {
			return connectorError(id, 5034, "CONNECTOR_REQUEST_FAILED", "Connector request failed. Try again explicitly.")
		}
		if opened != operation {
			select {
			case <-opened.PrepareDone():
			case <-time.After(31 * time.Second):
			}
			if !opened.Prepared() {
				return connectorFailure(id, connectors.ErrUnavailable)
			}
			return OK(id, connectorUIPayload(opened.Snapshot()))
		}
		ctx := context.Background()
		if c.transport != nil {
			ctx = c.transport.ctx
		}
		go func() {
			connectors.Drive(ctx, client, operation, reconnect, alias, repairID, func(op *connectors.Operation) {
				if !op.Settled() {
					emitConnectorRequest(c, op)
				}
			})
		}()
		select {
		case <-operation.PrepareDone():
		case <-ctx.Done():
			return connectorError(id, 5034, "CONNECTOR_REQUEST_FAILED", "Connector request failed. Try again explicitly.")
		}
		if !operation.Prepared() {
			return connectorFailure(id, connectors.ErrUnavailable)
		}
		return OK(id, connectorUIPayload(operation.Snapshot()))
	}
}

var timeNowConnector = func() time.Time { return time.Now() }

func randomConnectorID() string { return fmt.Sprintf("%x", timeNowConnector().UnixNano()) }

func connectorToolsetEnabled(dir string) bool {
	cfg, err := config.Load(filepath.Join(dir, "config.yaml"))
	if err != nil {
		return false
	}
	view := toolsets.NewView(cfg)
	names, _ := view.SelectToolNames(cfg, "desktop", nil, mapSection(cfg, "display"))
	for _, name := range names {
		if name == "manage_connections" {
			return true
		}
	}
	return false
}

func configConnectorEnabled(dir string) bool {
	cfg, err := config.LoadForSave(filepath.Join(dir, "config.yaml"))
	return err == nil && connectorConfigValue(cfg)
}

func connectorConfigValue(cfg *pyval.Map) bool {
	tools, _ := cfg.M["tools"].(*pyval.Map)
	if tools == nil {
		return true
	}
	if value, ok := tools.M["connectors"].(bool); ok {
		return value
	}
	if connectors, ok := tools.M["connectors"].(*pyval.Map); ok {
		if value, ok := connectors.M["enabled"].(bool); ok {
			return value
		}
	}
	return true
}

func connectorTargetMatches(operation *connectors.Operation, names []string, alias, repairID string) bool {
	for _, name := range names {
		target := operation.TargetSnapshot(name)
		if target == nil || alias != "" && strOrEmpty(target["alias"]) != alias || repairID != "" && strOrEmpty(target["connection_id"]) != repairID {
			return false
		}
	}
	return true
}

func connectorsReissue(c Conn, id any, operation *connectors.Operation, client *connectors.Client, names []string, alias, repairID, initiator string) any {
	for _, name := range names {
		target := operation.TargetSnapshot(name)
		if target == nil {
			return connectorError(id, 4004, "UNKNOWN_TARGET", "No such target on the open operation.")
		}
		state := strOrEmpty(target["state"])
		if state != "failed" && state != "expired" {
			return connectorError(id, 4002, "LINK_STILL_VALID", "Reopen the stored link.")
		}
		if repairID == "" {
			repairID = strOrEmpty(target["connection_id"])
		}
		if alias == "" {
			alias = strOrEmpty(target["alias"])
		}
	}
	client.Surface = "desktop"
	reply, err := client.StartConnections(operation.ID, names, true, alias, repairID)
	if err != nil {
		return connectorFailure(id, err)
	}
	for _, result := range reply.Results {
		target := operation.TargetSnapshot(result.Connector)
		if target == nil {
			continue
		}
		switch result.Status {
		case "active":
			_ = operation.Transition(result.Connector, "initiated", "user", nil)
			_ = operation.Transition(result.Connector, "connected", "backend_watcher", map[string]any{"connection_id": result.ConnectionID})
		case "initiated":
			_ = operation.Transition(result.Connector, "initiated", "user", map[string]any{"connect_url": result.ConnectURL, "connection_id": result.ConnectionID, "detail": firstConnectorText(result.StatusReason, result.Instruction)})
		default:
			_ = operation.Transition(result.Connector, "initiated", "user", nil)
			_ = operation.Transition(result.Connector, "failed", "backend_watcher", map[string]any{"detail": firstConnectorText(result.StatusReason, result.Instruction, "Connector request failed.")})
			_ = operation.Refresh(result.Connector, firstConnectorText(result.StatusReason, result.Instruction), "", "backend_watcher")
		}
	}
	return OK(id, connectorUIPayload(operation.Snapshot()))
}

func firstConnectorText(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func connectorUpdateHook(c Conn, operation *connectors.Operation) func(*connectors.Operation, *connectors.Change, map[string]any) {
	return func(_ *connectors.Operation, change *connectors.Change, snapshot map[string]any) {
		payload, _ := connectorUIPayload(snapshot).(map[string]any)
		if change != nil {
			payload["target"], payload["from"], payload["to"], payload["actor"], payload["detail"] = change.Target, change.From, change.To, change.Actor, change.Detail
		}
		if operation.Owner.Type == "account" {
			if targets, ok := payload["targets"].([]any); ok {
				for _, raw := range targets {
					if target, ok := raw.(map[string]any); ok {
						delete(target, "connect_url")
						delete(target, "connection_id")
					}
				}
			}
			payload["owner"] = map[string]any{"type": "account"}
			broadcastConnectorUpdate(c, "", payload)
			return
		}
		liveMu.Lock()
		sid := ""
		for runtime, session := range liveByRuntime {
			if session.SessionKey == operation.SessionKey && (session.ProfileHome == operation.ProfileHome || session.ProfileHome == "") {
				sid = runtime
				break
			}
		}
		liveMu.Unlock()
		if sid != "" {
			payload["owner"] = map[string]any{"type": "session", "session_id": sid}
			broadcastConnectorUpdate(c, sid, payload)
		}
	}
}

func emitConnectorRequest(c Conn, operation *connectors.Operation) {
	if operation.Owner.Type != "session" {
		return
	}
	liveMu.Lock()
	var sessions []*liveSession
	for _, session := range liveByRuntime {
		if session.SessionKey == operation.SessionKey && (session.ProfileHome == operation.ProfileHome || session.ProfileHome == "") {
			sessions = append(sessions, session)
		}
	}
	liveMu.Unlock()
	for _, session := range sessions {
		payload := connectorUIPayload(operation.RequestPayload()).(map[string]any)
		broadcastSessionEvent(c, session.RuntimeID, "connection.request", payload)
	}
}

func broadcastConnectorUpdate(c Conn, sid string, payload map[string]any) {
	if sid != "" {
		broadcastSessionEvent(c, sid, "connection.update", payload)
		return
	}
	var peers []Conn
	gatewayWatchers.Lock()
	for _, watcher := range gatewayWatchers.active {
		watcher.mu.Lock()
		for _, peer := range watcher.peers {
			peers = append(peers, peer)
		}
		watcher.mu.Unlock()
	}
	gatewayWatchers.Unlock()
	for _, peer := range peers {
		_ = peer.emit("", "connection.update", payload)
	}
}

func broadcastSessionEvent(c Conn, sid, kind string, payload map[string]any) {
	_ = c
	liveMu.Lock()
	session := liveByRuntime[sid]
	var peers []*ownerPeer
	if session != nil {
		for transport := range session.transports {
			if transport.peer != nil {
				peers = append(peers, transport.peer)
			}
		}
	}
	liveMu.Unlock()
	frame := map[string]any{"jsonrpc": "2.0", "method": "event", "params": map[string]any{"session_id": sid, "type": kind, "payload": payload}}
	for _, peer := range peers {
		_ = peer.send(frame)
	}
}

func connectorUIPayload(value any) any {
	if value == nil {
		return nil
	}
	switch value.(type) {
	case map[string]any, []any, string:
	default:
		raw, err := json.Marshal(value)
		if err == nil {
			var generic any
			if json.Unmarshal(raw, &generic) == nil {
				value = generic
			}
		}
	}
	switch item := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(item))
		for key, child := range item {
			if key == "connect_url" {
				if text, ok := child.(string); ok && connectors.ValidConnectURL(text) {
					out[key] = text
				} else if ok && text != "" {
					out[key] = "[invalid connector link omitted]"
				}
				continue
			}
			if connectorSecretKey(key) {
				if _, ok := child.(bool); !ok {
					out[key] = "[REDACTED]"
				}
				continue
			}
			out[key] = connectorUIPayload(child)
		}
		return out
	case []any:
		out := make([]any, 0, len(item))
		for _, child := range item {
			out = append(out, connectorUIPayload(child))
		}
		return out
	case string:
		return redact.Force(item)
	default:
		return value
	}
}

func connectorSecretKey(key string) bool {
	lower := strings.ToLower(key)
	for _, token := range []string{"secret", "token", "password", "authorization", "credential", "cookie", "api_key", "apikey"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}
