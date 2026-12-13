package tuigateway

import (
	"errors"
	"regexp"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/connectors"
)

func connectorOperationForRequest(c Conn, id any, p map[string]any) (*connectors.Client, string, *connectors.Operation, any) {
	client, dir, _, bad := connectorClient(c, id, p)
	if bad != nil {
		return nil, "", nil, bad
	}
	owner, sessionKey, bad := connectorOwner(c, id, p, dir)
	if bad != nil {
		return nil, "", nil, bad
	}
	opID := strOrEmpty(p["op_id"])
	if opID == "" {
		return nil, "", nil, connectorError(id, 4000, "INVALID_PARAMS", "Connector parameters are invalid.")
	}
	var operation *connectors.Operation
	if owner.Type == "session" {
		operation = connectors.Get(dir, sessionKey, opID)
	} else {
		operation = connectors.GetByID(dir, opID)
	}
	if operation == nil {
		return nil, "", nil, connectorError(id, 4004, "UNKNOWN_OPERATION", "No open operation with that op_id.")
	}
	return client, dir, operation, nil
}

func connectorOperationRPC(action string) Handler {
	return func(c Conn, id any, p map[string]any) any {
		if bad := RejectExtra(id, "connectors.operation."+action, p, "profile", "owner", "op_id"); bad != nil {
			return bad
		}
		_, _, operation, bad := connectorOperationForRequest(c, id, p)
		if bad != nil {
			return bad
		}
		if action == "wake" {
			operation.Wake()
			return OK(id, map[string]any{"status": "ok"})
		}
		return OK(id, connectorUIPayload(operation.Snapshot()))
	}
}

func connectorRespond(c Conn, id any, p map[string]any) any {
	if bad := RejectExtra(id, "connection.respond", p, "profile", "owner", "op_id", "result"); bad != nil {
		return bad
	}
	raw, ok := p["result"].(map[string]any)
	if !ok {
		return connectorError(id, 4002, "INVALID_ANSWER", "Connection answer is invalid.")
	}
	for key := range raw {
		if key != "targets" && key != "settled_by" && key != "said" {
			return connectorError(id, 4002, "INVALID_ANSWER", "Connection answer is invalid.")
		}
	}
	settledBy := ""
	if value, present := raw["settled_by"]; present && value != nil {
		text, ok := value.(string)
		if !ok || !oneOf(text, "all_resolved", "continue", "deadline", "interrupt") {
			return connectorError(id, 4002, "INVALID_ANSWER", "Connection answer is invalid.")
		}
		settledBy = text
	}
	targets := []map[string]any{}
	if value, present := raw["targets"]; present {
		rows, ok := value.([]any)
		if !ok {
			return connectorError(id, 4002, "INVALID_ANSWER", "Connection answer is invalid.")
		}
		for _, item := range rows {
			row, ok := item.(map[string]any)
			if !ok || !oneOf(strOrEmpty(row["status"]), "approved", "skipped") || strOrEmpty(row["name"]) == "" {
				return connectorError(id, 4002, "INVALID_ANSWER", "Connection answer is invalid.")
			}
			for key := range row {
				if !oneOf(key, "name", "status", "detail", "env") {
					return connectorError(id, 4002, "INVALID_ANSWER", "Connection answer is invalid.")
				}
			}
			if env, present := row["env"]; present && env != nil {
				if _, ok := env.(map[string]any); !ok {
					return connectorError(id, 4002, "INVALID_ANSWER", "Connection answer is invalid.")
				}
				for _, value := range env.(map[string]any) {
					if _, ok := value.(string); !ok {
						return connectorError(id, 4002, "INVALID_ANSWER", "Connection answer is invalid.")
					}
				}
			}
			targets = append(targets, row)
		}
	}
	_, _, operation, bad := connectorOperationForRequest(c, id, p)
	if bad != nil {
		return bad
	}
	settled, err := connectors.Respond(operation, targets, settledBy, strOrEmpty(raw["said"]), time.Now())
	if errors.Is(err, connectors.ErrUnknownTarget) {
		return connectorError(id, 4004, "UNKNOWN_TARGET", "No such target on the open operation.")
	}
	if err != nil {
		return connectorError(id, 4002, "INVALID_ANSWER", "Connection answer is invalid.")
	}
	return OK(id, map[string]any{"status": "ok", "settled": settled})
}

func oneOf(value string, choices ...string) bool {
	for _, choice := range choices {
		if value == choice {
			return true
		}
	}
	return false
}

func connectorAccountsResult(rows []connectors.Account) map[string]any {
	out := make([]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, connectorUIPayload(row))
	}
	return map[string]any{"accounts": out}
}

func connectorAccountRPC(action string) Handler {
	return func(c Conn, id any, p map[string]any) any {
		allowed := []string{"profile"}
		switch action {
		case "accounts":
			allowed = append(allowed, "connector")
		case "rename":
			allowed = append(allowed, "connection_id", "alias")
		case "remove":
			allowed = append(allowed, "connection_id")
		case "tools":
			allowed = append(allowed, "slug", "refresh")
		case "policy.set":
			allowed = append(allowed, "change", "expected_revision")
		}
		if bad := RejectExtra(id, "connectors."+action, p, allowed...); bad != nil {
			return bad
		}
		client, _, _, bad := connectorClient(c, id, p)
		if bad != nil {
			return bad
		}
		if c.Authority != nil && strOrEmpty(p["profile"]) != "" && strOrEmpty(p["profile"]) != "default" && strOrEmpty(p["profile"]) != c.Authority.Profile {
			return refused(id, "profile_mismatch", "profile")
		}
		filter := ""
		connectionID := strOrEmpty(p["connection_id"])
		alias := strOrEmpty(p["alias"])
		slug := strOrEmpty(p["slug"])
		refresh := false
		revision := strOrEmpty(p["expected_revision"])
		var change map[string]any
		switch action {
		case "accounts":
			if raw, present := p["connector"]; present && raw != nil {
				value, ok := raw.(string)
				if !ok || !connectors.SlugRe.MatchString(value) {
					return connectorError(id, 4000, "INVALID_PARAMS", "connector must be a slug.")
				}
				filter = value
			}
		case "rename":
			if connectionID == "" || !connectors.AliasRe.MatchString(alias) {
				return connectorError(id, 4000, "INVALID_PARAMS", "connection_id and a valid alias are required.")
			}
		case "remove":
			if connectionID == "" {
				return connectorError(id, 4000, "INVALID_PARAMS", "Connector parameters are invalid.")
			}
		case "tools":
			if !connectors.SlugRe.MatchString(slug) {
				return connectorError(id, 4000, "INVALID_PARAMS", "Connector parameters are invalid.")
			}
			if raw, present := p["refresh"]; present {
				value, ok := raw.(bool)
				if !ok {
					return connectorError(id, 4000, "INVALID_PARAMS", "Connector parameters are invalid.")
				}
				refresh = value
			}
		case "policy.set":
			var ok bool
			change, ok = p["change"].(map[string]any)
			if !ok || !ulidRe.MatchString(revision) {
				return connectorError(id, 4000, "INVALID_PARAMS", "Connector parameters are invalid.")
			}
		}
		createsGuest := action == "rename" || action == "remove" || action == "tools" || action == "policy.set"
		if createsGuest {
			if err := client.Authorize(true); err != nil {
				return connectorFailure(id, err)
			}
		}
		switch action {
		case "catalog":
			hadIdentity, err := client.PassiveAuthorize()
			if err != nil && hadIdentity {
				return connectorFailure(id, err)
			}
			rows, err := client.Catalog(!hadIdentity)
			if err != nil {
				return connectorFailure(id, err)
			}
			return OK(id, map[string]any{"connectors": rows})
		case "accounts":
			hadIdentity, err := client.PassiveAuthorize()
			if err != nil && hadIdentity {
				return connectorFailure(id, err)
			}
			if !hadIdentity {
				return OK(id, map[string]any{"accounts": []any{}})
			}
			rows, err := client.Accounts()
			if err != nil {
				return connectorFailure(id, err)
			}
			filtered := make([]connectors.Account, 0, len(rows))
			for _, row := range rows {
				if filter == "" || row.Connector == filter {
					filtered = append(filtered, row)
				}
			}
			return OK(id, connectorAccountsResult(filtered))
		case "rename", "remove":
			if action == "remove" {
				row, err := client.RemoveAccount(connectionID)
				if err != nil {
					return connectorFailure(id, err)
				}
				return OK(id, row)
			}
			row, err := client.RenameAccount(connectionID, alias)
			if err != nil {
				return connectorFailure(id, err)
			}
			return OK(id, connectorUIPayload(row))
		case "tools":
			listing, err := client.Tools(slug, refresh)
			if err != nil {
				if errors.Is(err, connectors.ErrInvalid) {
					return connectorError(id, 4041, "CONNECTOR_NOT_FOUND", "Connector not found.")
				}
				return connectorFailure(id, err)
			}
			return OK(id, connectorUIPayload(listing))
		case "policy.get":
			if err := client.Authorize(false); err != nil {
				return connectorFailure(id, err)
			}
			policy, err := client.Policy()
			if err != nil {
				return connectorFailure(id, err)
			}
			return OK(id, connectorUIPayload(policy))
		case "policy.set":
			policy, err := client.Policy()
			if err != nil {
				return connectorFailure(id, err)
			}
			var member map[string]any
			for _, layer := range policy.Layers {
				if layer.Kind == "member" {
					member = layer.Body
				}
			}
			body, err := connectors.ComposePolicy(member, change)
			if err != nil {
				return connectorError(id, 4000, "INVALID_POLICY", "Connector policy change is invalid.")
			}
			body["expectedRevision"] = revision
			result, err := client.SetPolicy(body)
			if err != nil {
				return connectorFailure(id, err)
			}
			return OK(id, connectorUIPayload(result))
		}
		return connectorError(id, 4000, "INVALID_PARAMS", "Connector parameters are invalid.")
	}
}

var ulidRe = regexp.MustCompile(`^[0-7][0-9A-HJKMNP-TV-Z]{25}$`)
