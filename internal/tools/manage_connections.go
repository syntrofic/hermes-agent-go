package tools

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/connectors"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

const (
	managedConnectionNote = "Settled once. connected → use the app now; skipped → the user chose Not now, do not connect it " +
		"or route around it; not_connected → ask the user what to do, never re-mint on your own. " +
		"A later request from the USER for that same app is not a re-ask — run it. " +
		"If you named an account, tell the user its name and that they can rename it."
	managedNoCardNote = "Show each connect_url to the user; they open it in a browser to authorize. Ask them to tell you " +
		"when they are done, then check with action 'status'. Do not call connect again for the same app."
	managedDisplayNote = "The connector card shows only in the Hermes desktop app. Tell the user to connect apps from the " +
		"desktop app or the portal."
	mcpConnectionNote = "Settled once; do not re-ask on your own for any target the user skipped or that timed out, but " +
		"a later request from the USER for that same app is not a re-ask — run it. Connected " +
		"targets' tools are available now through tool_describe/tool_call and are named under " +
		"tools_listing. A target with discovery_error is authorized but its tools are unavailable; " +
		"retry discovery with manage_connections using that target's authorize or install action " +
		"without asking for consent again."
	mcpNoCardNote = "No connection card is drawn for this turn. Show any connect_url to the user so they " +
		"open it in a browser, then ask them to say when they are done. Connected targets' tools are " +
		"available now through tool_describe/tool_call and are named under tools_listing. A target with " +
		"discovery_error is authorized but its tools are unavailable; retry discovery with " +
		"manage_connections using that target's authorize or install action without asking for consent " +
		"again. Do not re-ask on your own for skipped or timed-out targets, but a later request from " +
		"the USER for that same app is not a re-ask — run it."
	managedStatusHint = "connected=false means calls to that connector will return CONNECTION_REQUIRED. " +
		"Use action 'connect' to start an authorization. 'accounts' lists each account by its name " +
		"(alias) and the vendor's label; address an unnamed account by its label. A retired account was " +
		"replaced by a reconnect and is kept only for the record."
)

var connectionActions = []string{"display", "status", "connect", "reconnect", "rename", "install", "enable", "authorize"}
var connectionAliasRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
var managedConnectionClientFactory connectionClientFactory

type hostedConnectionTarget struct {
	Name, Alias, To string
}

type normalizedConnectionTargets struct {
	managed []hostedConnectionTarget
	mcp     []string
}

func ManageConnections(args map[string]any, env Env) string {
	action := strings.ToLower(strings.TrimSpace(argString(args, "action", "status")))
	targets, targetErr := normalizeConnectionTargets(args["connectors"])
	if targetErr != "" {
		return officialJSON(map[string]any{"error": targetErr})
	}
	if validationErr := validateConnectionAction(action, targets); validationErr != "" {
		return officialJSON(map[string]any{"error": validationErr})
	}
	if action == "install" || action == "enable" || action == "authorize" {
		return runMCPConnectionAction(action, targets.mcp, env)
	}
	client, err := managedClientFor(env, managedConnectionClientFactory)
	if err != nil {
		return officialJSON(map[string]any{"error": managedGatewayFailure(err)})
	}
	if concrete, ok := client.(*connectors.Client); ok && !concrete.Available() {
		return officialJSON(map[string]any{"error": "Connectors are not available in this session."})
	}
	switch action {
	case "rename":
		return renameManagedConnection(client, targets.managed[0])
	case "status":
		return managedConnectionStatus(client, targets.managed)
	case "display":
		if env.ConnectionCallback == nil || !env.CardSurface {
			return officialJSON(map[string]any{
				"connectors": managedConnectorRows(client, nil), "hint": managedStatusHint, "note": managedDisplayNote,
			})
		}
		return runManagedDisplay(client, targets.managed, env)
	default:
		if len(targets.managed) == 0 {
			return officialJSON(map[string]any{"error": fmt.Sprintf("'%s' requires 'connectors': the connector slugs to authorize (e.g. [\"gmail\"]). Use action 'status' to list them.", action)})
		}
		return runManagedConnections(client, action, targets.managed, argBool(args, "force", false), env)
	}
}

func normalizeConnectionTargets(raw any) (normalizedConnectionTargets, string) {
	out := normalizedConnectionTargets{}
	if raw == nil {
		return out, ""
	}
	if text, ok := raw.(string); ok {
		raw = []any{text}
	} else if item, ok := raw.(map[string]any); ok {
		raw = []any{item}
	}
	list, ok := raw.([]any)
	if !ok {
		return out, "'connectors' must be a list of names or {name, mcp} objects."
	}
	seenManaged := map[string]bool{}
	seenMCP := map[string]bool{}
	for _, rawItem := range list {
		name, alias, to := "", "", ""
		isMCP := false
		if item, ok := rawItem.(map[string]any); ok {
			unknown := []string{}
			for key := range item {
				if key != "name" && key != "mcp" && key != "alias" && key != "to" {
					unknown = append(unknown, key)
				}
			}
			if len(unknown) > 0 {
				sort.Strings(unknown)
				return out, fmt.Sprintf("unknown target field(s) %s: a target is {\"name\": \"<slug>\"} or {\"name\": \"<server>\", \"mcp\": true}. Transport, URLs and credentials come from the catalog manifest, never from the call.", strings.Join(unknown, ", "))
			}
			name = strings.ToLower(strings.TrimSpace(argString(item, "name", "")))
			isMCP, _ = item["mcp"].(bool)
			if isMCP {
				if _, ok := item["alias"]; ok {
					return out, "'alias' and 'to' name hosted connector accounts; an MCP target takes neither."
				}
				if _, ok := item["to"]; ok {
					return out, "'alias' and 'to' name hosted connector accounts; an MCP target takes neither."
				}
			}
			alias = strings.TrimSpace(argString(item, "alias", ""))
			to = strings.TrimSpace(argString(item, "to", ""))
		} else {
			name = strings.ToLower(strings.TrimSpace(fmt.Sprint(rawItem)))
			if rawItem == nil {
				name = ""
			}
		}
		if name == "" {
			return out, "every target needs a non-empty 'name'."
		}
		if isMCP {
			if !seenMCP[name] {
				seenMCP[name] = true
				out.mcp = append(out.mcp, name)
			}
			continue
		}
		key := name + "\x00" + alias
		if !seenManaged[key] {
			seenManaged[key] = true
			out.managed = append(out.managed, hostedConnectionTarget{Name: name, Alias: alias, To: to})
		}
	}
	return out, ""
}

func validateConnectionAction(action string, targets normalizedConnectionTargets) string {
	if !connectionActionKnown(action) {
		return fmt.Sprintf("action must be one of %s. install, enable, authorize apply to local MCP servers (targets {\"name\": ..., \"mcp\": true}); the rest apply to managed connectors. Disconnecting an account is done by the user in the Nous Portal dashboard, not through this tool.", strings.Join(connectionActions, ", "))
	}
	mcpAction := action == "install" || action == "enable" || action == "authorize"
	if mcpAction {
		if len(targets.managed) > 0 {
			names := []string{}
			for _, target := range targets.managed {
				names = append(names, target.Name)
			}
			return fmt.Sprintf("'%s' is an MCP action: every target must carry \"mcp\": true (got managed connector(s) %s). Managed connectors use connect / reconnect / status.", action, strings.Join(names, ", "))
		}
		if len(targets.mcp) == 0 {
			return fmt.Sprintf("'%s' requires 'connectors': the MCP server name(s), e.g. [{\"name\": \"linear\", \"mcp\": true}].", action)
		}
		return ""
	}
	if len(targets.mcp) > 0 {
		return fmt.Sprintf("'%s' is a managed-connector action; MCP targets (%s) use install, enable, authorize.", action, strings.Join(targets.mcp, ", "))
	}
	if action != "rename" {
		for _, target := range targets.managed {
			if target.To != "" {
				return "'to' is the new name of an account and applies to action rename only."
			}
		}
	}
	if action == "display" {
		for _, target := range targets.managed {
			if target.Alias != "" {
				return "display takes connector slugs to suggest (e.g. [\"gmail\"]); accounts are named on connect."
			}
		}
	}
	if action == "rename" {
		if len(targets.managed) != 1 || targets.managed[0].Alias == "" || targets.managed[0].To == "" {
			return "rename takes exactly one target {\"name\": \"<slug>\", \"alias\": \"<current name>\", \"to\": \"<new name>\"}. Use action status to list each connector's accounts."
		}
		if !connectionAliasRE.MatchString(targets.managed[0].To) {
			return fmt.Sprintf("'to' %q is not a valid account name: use 1-32 lowercase letters, digits or '-', starting with a letter or digit.", targets.managed[0].To)
		}
		return ""
	}
	aliases := 0
	for _, target := range targets.managed {
		if target.Alias != "" {
			aliases++
			if action != "reconnect" && !connectionAliasRE.MatchString(target.Alias) {
				return fmt.Sprintf("'alias' %q is not a valid account name: use 1-32 lowercase letters, digits or '-', starting with a letter or digit.", target.Alias)
			}
		}
	}
	if aliases > 1 || aliases == 1 && len(targets.managed) > 1 {
		return "a call with an 'alias' takes that one target only; name other accounts in separate calls."
	}
	return ""
}

func connectionActionKnown(action string) bool {
	for _, candidate := range connectionActions {
		if candidate == action {
			return true
		}
	}
	return false
}

func managedGatewayFailure(err error) string {
	var connectorsError *connectors.Error
	if errors.As(err, &connectorsError) {
		switch {
		case connectorsError.Status == 405:
			return "This Nous Portal cannot rename connector accounts yet."
		case connectorsError.Status == 409 || connectorsError.Code == "alias_taken":
			return "That name is already used."
		case connectorsError.Code == "connection_not_found":
			return "That connector account no longer exists. Use action status to list accounts."
		}
	}
	return fmt.Sprintf("The connector gateway request failed: %s. If this persists, the user can manage connections in the Nous Portal.", redact.Force(err.Error()))
}

func managedConnectorRows(client connectionClient, wanted map[string]bool) []any {
	rows, _ := client.ListConnectors()
	out := []any{}
	for _, row := range rows {
		name := strings.ToLower(row.Connector)
		if wanted != nil && !wanted[name] {
			continue
		}
		out = append(out, map[string]any{
			"connector": name, "enabled": row.Enabled, "connected": row.Connected,
		})
	}
	return out
}

func managedConnectionStatus(client connectionClient, targets []hostedConnectionTarget) string {
	rows, err := client.ListConnectors()
	if err != nil {
		return officialJSON(map[string]any{"error": managedGatewayFailure(err)})
	}
	wanted := map[string]bool{}
	for _, target := range targets {
		wanted[target.Name] = true
	}
	accounts, _ := client.Accounts()
	bySlug := map[string][]any{}
	for _, row := range accounts {
		entry := map[string]any{"alias": row.Alias, "label": row.Label, "status": row.Status, "active": row.Active}
		if row.Disabled {
			entry["retired"] = true
		}
		bySlug[strings.ToLower(row.Connector)] = append(bySlug[strings.ToLower(row.Connector)], entry)
	}
	items := []any{}
	known := map[string]bool{}
	for _, row := range rows {
		name := strings.ToLower(row.Connector)
		known[name] = true
		if len(wanted) > 0 && !wanted[name] {
			continue
		}
		items = append(items, map[string]any{
			"connector": name, "enabled": row.Enabled, "connected": row.Connected,
			"accounts": bySlug[name],
		})
	}
	out := map[string]any{"connectors": items, "hint": managedStatusHint}
	if unknown := unknownManagedTargets(targets, known); len(unknown) > 0 {
		out["unknown"] = unknown
	}
	return officialJSON(out)
}

func unknownManagedTargets(targets []hostedConnectionTarget, known map[string]bool) map[string]string {
	out := map[string]string{}
	for _, target := range targets {
		if !known[target.Name] {
			out[target.Name] = fmt.Sprintf("'%s' is not a connector slug; manage_connections status lists them", target.Name)
		}
	}
	return out
}

func renameManagedConnection(client connectionClient, target hostedConnectionTarget) string {
	accounts, err := client.Accounts()
	if err != nil {
		return officialJSON(map[string]any{"error": managedGatewayFailure(err)})
	}
	rows := []connectors.Account{}
	for _, row := range accounts {
		if strings.EqualFold(row.Connector, target.Name) {
			rows = append(rows, row)
		}
	}
	matches := []connectors.Account{}
	for _, row := range rows {
		if row.Alias != nil && *row.Alias == target.Alias {
			matches = append(matches, row)
		}
	}
	if len(matches) == 0 {
		for _, row := range rows {
			if row.Alias == nil && row.Label == target.Alias {
				matches = append(matches, row)
			}
		}
	}
	if len(matches) != 1 {
		names := []string{}
		for _, row := range rows {
			name := row.Label
			if row.Alias != nil && *row.Alias != "" {
				name = *row.Alias
			}
			if name != "" {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		found := fmt.Sprintf("The user has no %s account.", target.Name)
		if len(names) > 0 {
			found = fmt.Sprintf("Its accounts are: %s.", strings.Join(names, ", "))
		}
		what := "No"
		if len(matches) > 1 {
			what = "More than one"
		}
		return officialJSON(map[string]any{"error": fmt.Sprintf("%s %s account is called %q. %s", what, target.Name, target.Alias, found)})
	}
	account, err := client.RenameAccount(matches[0].ConnectionID, target.To)
	if err != nil {
		return officialJSON(map[string]any{"error": managedGatewayFailure(err)})
	}
	return officialJSON(map[string]any{
		"renamed": map[string]any{"connector": account.Connector, "alias": account.Alias, "label": account.Label},
		"notice":  fmt.Sprintf("Tell the user their %s account %q is now called %q.", target.Name, target.Alias, target.To),
	})
}

func runManagedConnections(client connectionClient, action string, targets []hostedConnectionTarget, force bool, env Env) string {
	now := time.Now()
	opTargets := []*connectors.Target{}
	for _, target := range targets {
		opTargets = append(opTargets, &connectors.Target{Name: target.Name, Kind: "connector", Action: action, State: "pending", Alias: target.Alias})
	}
	op := connectors.NewOperation(connectionProfileHome(env), connectionSessionKey(env), connectionOwner(env), opTargets, now)
	if env.ConnectionCallback == nil || !env.CardSurface {
		prepareManagedConnections(client, op, action, force)
		payload := connectionOperationResult(op, true)
		status := "settled"
		for _, target := range op.Targets {
			if target.State == "initiated" {
				status = "initiated"
			}
		}
		payload["status"] = status
		payload["note"] = managedNoCardNote
		for _, target := range targets {
			if target.Alias != "" {
				payload["note"] = payload["note"].(string) + " You named this account: tell the user its name and that they can rename it."
				break
			}
		}
		return officialJSON(payload)
	}
	opened, err := connectors.Open(op)
	if err != nil {
		return officialJSON(map[string]any{"error": "a connection operation is already open in this session; it settles when the user finishes with the card, on Continue, or at its deadline. Do not start another."})
	}
	defer connectors.Close(opened)
	prepareManagedConnections(client, opened, action, force)
	opened.SettleIfResolved(now)
	if !opened.Settled() {
		env.ConnectionCallback(opened.RequestPayload())
		watchConnectionOperation(env, opened, client, nil)
	}
	payload := connectionOperationResult(opened, false)
	payload["status"], payload["note"] = "settled", managedConnectionNote
	return officialJSON(payload)
}

func prepareManagedConnections(client connectionClient, op *connectors.Operation, action string, force bool) {
	names := []string{}
	for _, target := range op.Targets {
		names = append(names, target.Name)
	}
	repair := append([]string(nil), names...)
	connectionID, alias := "", ""
	if action == "reconnect" && !force {
		rows, err := client.ListConnectors()
		if err == nil {
			status := map[string]connectors.ConnectorRow{}
			for _, row := range rows {
				status[strings.ToLower(row.Connector)] = row
			}
			repair = nil
			for _, name := range names {
				if row, ok := status[name]; ok && row.Connected {
					_ = op.Transition(name, "initiated", "backend_watcher", nil)
					_ = op.Transition(name, "connected", "backend_watcher", nil)
				} else {
					repair = append(repair, name)
				}
			}
		}
		for _, target := range op.Targets {
			if target.Alias == "" {
				continue
			}
			accounts, _ := client.Accounts()
			for _, account := range accounts {
				if !strings.EqualFold(account.Connector, target.Name) || account.Disabled {
					continue
				}
				if account.Alias != nil && *account.Alias == target.Alias || account.Alias == nil && account.Label == target.Alias {
					if account.Status == "active" {
						_ = op.Transition(target.Name, "initiated", "backend_watcher", nil)
						_ = op.Transition(target.Name, "connected", "backend_watcher", map[string]any{"connection_id": account.ConnectionID})
					} else {
						connectionID = account.ConnectionID
					}
				}
			}
		}
	}
	if len(repair) == 0 {
		op.SettleIfResolved(time.Now())
		return
	}
	for _, target := range op.Targets {
		if target.Alias != "" && connectionID == "" {
			alias = target.Alias
		}
	}
	reply, err := client.StartConnections(op.ID, repair, action == "reconnect", alias, connectionID)
	if err != nil || len(reply.Results) == 0 {
		for _, name := range repair {
			_ = op.Transition(name, "failed", "backend_watcher", map[string]any{"detail": "Connector request failed."})
		}
		op.SettleIfResolved(time.Now())
		return
	}
	for _, result := range reply.Results {
		target := op.Target(result.Connector)
		if target == nil {
			continue
		}
		switch result.Status {
		case "active":
			_ = op.Transition(result.Connector, "initiated", "backend_watcher", nil)
			_ = op.Transition(result.Connector, "connected", "backend_watcher", map[string]any{"connection_id": result.ConnectionID})
		case "initiated":
			_ = op.Transition(result.Connector, "initiated", "backend_watcher", map[string]any{
				"connect_url": result.ConnectURL, "connection_id": result.ConnectionID,
				"detail": firstNonEmpty(result.StatusReason, result.Instruction),
			})
		default:
			_ = op.Transition(result.Connector, "failed", "backend_watcher", map[string]any{"detail": firstNonEmpty(result.StatusReason, result.Instruction, "Connector request failed.")})
		}
	}
	op.SettleIfResolved(time.Now())
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func watchConnectionOperation(env Env, op *connectors.Operation, client connectionClient, observe func()) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if op.Settled() {
			return
		}
		now := time.Now()
		if !now.Before(op.DeadlineAt) {
			op.Settle("deadline", now)
			return
		}
		if observe != nil {
			observe()
		}
		if op.SettleIfResolved(time.Now()) || op.Settled() {
			return
		}
		for _, row := range op.TargetsSnapshot() {
			name, _ := row["name"].(string)
			connectionID, _ := row["connection_id"].(string)
			state, _ := row["state"].(string)
			if state != "pending" && state != "initiated" || connectionID == "" {
				continue
			}
			if client != nil {
				account, err := client.AccountStatus(connectionID)
				if err != nil {
					continue
				}
				applyManagedAccountStatus(op, name, account)
			}
		}
		if op.SettleIfResolved(time.Now()) || op.Settled() {
			return
		}
		op.WaitWake(now.Add(time.Second))
		select {
		case <-connectionContext(env).Done():
			op.Settle("interrupt", time.Now())
			return
		default:
		}
	}
}

func applyManagedAccountStatus(op *connectors.Operation, name string, account connectors.Account) {
	to, actor := "", ""
	switch account.Status {
	case "active":
		to, actor = "connected", "backend_watcher"
	case "failed", "revoked", "inactive":
		to, actor = "failed", "backend_watcher"
	case "expired":
		to, actor = "expired", "clock"
	}
	if to == "" {
		return
	}
	fields := map[string]any{"connection_id": account.ConnectionID}
	if account.StatusReason != nil {
		fields["detail"] = *account.StatusReason
	}
	_ = op.Transition(name, to, actor, fields)
}

func runManagedDisplay(client connectionClient, targets []hostedConnectionTarget, env Env) string {
	before := map[string]bool{}
	rows, _ := client.ListConnectors()
	for _, row := range rows {
		if row.Connected {
			before[strings.ToLower(row.Connector)] = true
		}
	}
	suggested := []string{}
	for _, target := range targets {
		suggested = append(suggested, target.Name)
	}
	op := connectors.NewOperation(connectionProfileHome(env), connectionSessionKey(env), connectionOwner(env), nil, time.Now())
	opened, err := connectors.Open(op)
	if err != nil {
		return officialJSON(map[string]any{"error": "a connection operation is already open in this session; it settles when the user finishes with the card, on Continue, or at its deadline. Do not start another."})
	}
	defer connectors.Close(opened)
	payload := opened.RequestPayload()
	payload["display"] = map[string]any{"suggested": suggested}
	env.ConnectionCallback(payload)
	watchConnectionOperation(env, opened, client, nil)
	after := map[string]bool{}
	rows, _ = client.ListConnectors()
	for _, row := range rows {
		if row.Connected {
			after[strings.ToLower(row.Connector)] = true
		}
	}
	newly := []string{}
	for name := range after {
		if !before[name] {
			newly = append(newly, name)
		}
	}
	sort.Strings(newly)
	result := map[string]any{"connected": sortedConnectionNames(mapKeys(after)), "newly_connected": newly, "suggested": suggested}
	if opened.Snapshot()["settled_by"] == "deadline" {
		result["timed_out"] = true
	}
	return officialJSON(result)
}

func mapKeys(values map[string]bool) []string {
	out := make([]string, 0, len(values))
	for name := range values {
		out = append(out, name)
	}
	return out
}

func connectionOperationResult(op *connectors.Operation, withURLs bool) map[string]any {
	payload := op.Snapshot()
	rows := []any{}
	for _, target := range op.TargetsSnapshot() {
		delete(target, "resolved")
		delete(target, "connection_id")
		delete(target, "instructions")
		if !withURLs {
			delete(target, "connect_url")
		}
		rows = append(rows, target)
	}
	payload["targets"] = rows
	return payload
}
