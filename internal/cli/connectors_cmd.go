package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() {
	for _, path := range []string{"connectors", "connectors accounts", "connectors connect", "connectors disconnect", "connectors list", "connectors rename"} {
		Register(path, cmdConnectors)
	}
}

var connectorAlias = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
var connectorSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

type connectorAccount struct {
	Connector, ConnectionID, Alias, Label, Status, StatusReason string
	Disabled                                                    bool
}

func (row connectorAccount) name() string { return cmp.Or(row.Alias, row.Label, row.ConnectionID) }
func (row connectorAccount) display() string {
	if row.Alias != "" {
		return row.Alias
	}
	return row.name() + " (unnamed)"
}

func cmdConnectors(c *Ctx) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	client, err := newConnectorClient(ctx)
	if err == nil {
		err = client.run(c)
	}
	if ctx.Err() != nil {
		fmt.Fprint(c.Stdout, "\nStopped waiting.\n")
		return 130
	}
	if err != nil {
		msg := err.Error()
		if client != nil {
			msg = client.public(msg)
		}
		fmt.Fprintln(c.Stderr, msg)
		return 1
	}
	return 0
}

func (cc *connectorClient) run(c *Ctx) error {
	action := strArg(c, "connectors_action")
	app := strings.ToLower(strings.TrimSpace(strArg(c, "app")))
	alias := strArg(c, "alias")
	reconnect := boolArg(c, "reconnect")
	if action == "rename" || action == "connect" && !reconnect && alias != "" {
		name := alias
		if action == "rename" {
			name = strArg(c, "to")
		}
		if !connectorAlias.MatchString(name) {
			return fmt.Errorf("Invalid name %s. Use 1 to 32 lowercase letters, digits or hyphens, starting with a letter or digit.", pyval.Repr(name))
		}
	}
	list := action == "" || action == "list" || action == "ls"
	if action == "connect" && !connectorSlug.MatchString(app) {
		return errors.New("connector must be a slug")
	}
	if err := cc.authorize(list || action == "connect" && !reconnect); err != nil {
		return err
	}
	if list {
		return cc.list(c)
	}
	if action == "connect" && !reconnect {
		return cc.connect(c, app, alias, "")
	}
	rows, err := cc.accounts(app)
	if err != nil {
		return err
	}
	if action == "accounts" {
		cc.showAccounts(c, app, rows)
		return nil
	}
	if action == "rename" {
		alias = strArg(c, "name")
	}
	row, err := pickConnectorAccount(app, alias, action != "connect", rows)
	if err != nil {
		return err
	}
	name := row.name()
	endpoint := cc.portal + "/api/v1/connectors/accounts/" + url.PathEscape(row.ConnectionID)
	var result connectorAccount
	switch action {
	case "connect":
		if row.Status == "active" && !boolArg(c, "force") {
			fmt.Fprintf(c.Stdout, "%s account %s is connected. Nothing to repair; pass --force to sign in again.\n", cc.public(app), cc.public(name))
			return nil
		}
		return cc.connect(c, app, name, row.ConnectionID)
	case "disconnect":
		if !boolArg(c, "yes") {
			if !stdinIsTerminal(c.Stdin) {
				return errors.New("Refusing to remove an account without confirmation. Pass --yes to confirm.")
			}
			answer, ok := authInput(c, fmt.Sprintf("Remove %s account %s? This signs Hermes out of it. [y/N] ", cc.public(app), cc.public(name)))
			if !ok || !strings.EqualFold(answer, "yes") && !strings.EqualFold(answer, "y") {
				fmt.Fprintln(c.Stdout, "Nothing removed.")
				return nil
			}
		}
		if err := cc.request("DELETE", endpoint, nil, &result); err != nil {
			return err
		}
		if result.ConnectionID != row.ConnectionID || result.Status != "removed" || result.Connector != row.Connector {
			return errConnectorResponse
		}
		fmt.Fprintf(c.Stdout, "Removed %s account %s.\n", cc.public(app), cc.public(name))
	case "rename":
		to := strArg(c, "to")
		if err := cc.request("PATCH", endpoint, map[string]string{"alias": to}, &result); err != nil {
			var failure *connectorFailure
			if errors.As(err, &failure) {
				switch {
				case failure.status == 409:
					return fmt.Errorf("The name %s is already used by another %s account.", to, app)
				case failure.code == "connection_not_found":
					return errors.New("That account no longer exists.")
				case failure.status == 404 || failure.status == 405:
					return errors.New("This Nous Portal cannot rename connector accounts yet.")
				}
			}
			return err
		}
		if result.ConnectionID != row.ConnectionID || result.Alias != to || result.Connector != row.Connector {
			return errConnectorResponse
		}
		fmt.Fprintf(c.Stdout, "Renamed %s account %s to %s.\n", cc.public(app), cc.public(name), to)
	}
	return nil
}

type connectorListing struct {
	Connector string
	Connected bool
}

func (cc *connectorClient) list(c *Ctx) error {
	var rows []connectorListing
	cursor := ""
	width := 0
	for page := 0; page < 20; page++ {
		endpoint := cc.gateway + "/v1/connectors?limit=50"
		if cursor != "" {
			endpoint += "&cursor=" + url.QueryEscape(cursor)
		}
		var reply struct {
			Items      []connectorListing
			NextCursor string
		}
		if err := cc.request("GET", endpoint, nil, &reply); err != nil {
			return err
		}
		if reply.Items == nil {
			return errConnectorResponse
		}
		for _, row := range reply.Items {
			if !connectorSlug.MatchString(row.Connector) {
				return errConnectorResponse
			}
			width = max(width, len(row.Connector))
		}
		rows = append(rows, reply.Items...)
		cursor = reply.NextCursor
		if cursor == "" {
			break
		}
	}
	if cursor != "" {
		return errors.New("connector list pagination incomplete")
	}
	if len(rows) == 0 {
		fmt.Fprintln(c.Stdout, "No connectors are available.")
		return nil
	}
	slices.SortStableFunc(rows, func(a, b connectorListing) int { return strings.Compare(a.Connector, b.Connector) })
	for _, row := range rows {
		state := "not connected"
		if row.Connected {
			state = "connected"
		}
		fmt.Fprintf(c.Stdout, "%-*s  %s\n", width, cc.public(row.Connector), state)
	}
	return nil
}

func (cc *connectorClient) accounts(app string) ([]connectorAccount, error) {
	var reply struct{ Accounts []connectorAccount }
	if err := cc.request("GET", cc.portal+"/api/v1/connectors/accounts", nil, &reply); err != nil {
		return nil, err
	}
	if reply.Accounts == nil {
		return nil, errConnectorResponse
	}
	var out []connectorAccount
	for _, row := range reply.Accounts {
		if app != "" && !strings.EqualFold(row.Connector, app) {
			continue
		}
		if row.ConnectionID == "" || row.ConnectionID == "." || row.ConnectionID == ".." || row.Status == "" || row.Connector == "" {
			return nil, errConnectorResponse
		}
		out = append(out, row)
	}
	return out, nil
}

func (cc *connectorClient) showAccounts(c *Ctx, app string, rows []connectorAccount) {
	if len(rows) == 0 {
		if app != "" {
			fmt.Fprintf(c.Stdout, "You have no %s account.\n", cc.public(app))
		} else {
			fmt.Fprintln(c.Stdout, "You have no connected accounts.")
		}
		return
	}
	slices.SortStableFunc(rows, func(a, b connectorAccount) int {
		return cmp.Or(strings.Compare(a.Connector, b.Connector), strings.Compare(a.name(), b.name()))
	})
	var table [][3]string
	apps, names, retired := 0, 0, 0
	for _, row := range rows {
		status := row.Status
		if row.Disabled {
			if !boolArg(c, "all") {
				retired++
				continue
			}
			status += " (retired)"
		}
		fields := [3]string{cc.public(row.Connector), cc.public(row.display()), cc.public(status)}
		table = append(table, fields)
		apps = max(apps, utf8.RuneCountInString(fields[0]))
		names = max(names, utf8.RuneCountInString(fields[1]))
	}
	for _, row := range table {
		fmt.Fprintf(c.Stdout, "%-*s  %-*s  %s\n", apps, row[0], names, row[1], row[2])
	}
	if retired != 0 {
		fmt.Fprintf(c.Stdout, "%d retired (use --all to list)\n", retired)
	}
}

// Explicit aliases take priority over labels. Labels identify unnamed accounts only.
func pickConnectorAccount(app, alias string, includeRetired bool, rows []connectorAccount) (connectorAccount, error) {
	var all, named, unnamed []connectorAccount
	var names []string
	for _, row := range rows {
		if row.Disabled && (!includeRetired || alias == "") {
			continue
		}
		all = append(all, row)
		names = append(names, row.name())
		if row.Alias == alias {
			named = append(named, row)
		} else if row.Alias == "" && row.Label == alias {
			unnamed = append(unnamed, row)
		}
	}
	hint := fmt.Sprintf("You have no %s account.", app)
	if len(names) > 0 {
		slices.Sort(names)
		hint = "Its accounts are: " + strings.Join(slices.Compact(names), ", ") + "."
	}
	if alias == "" {
		switch len(all) {
		case 0:
			return connectorAccount{}, errors.New(hint)
		case 1:
			return all[0], nil
		default:
			return connectorAccount{}, fmt.Errorf("You have more than one %s account. Pass --alias to pick one. %s", app, hint)
		}
	}
	if len(named) == 0 {
		named = unnamed
	}
	if len(named) != 1 {
		how := "No"
		if len(named) > 1 {
			how = "More than one"
		}
		return connectorAccount{}, fmt.Errorf("%s %s account is called %s. %s", how, app, pyval.Repr(alias), hint)
	}
	return named[0], nil
}

func connectorTitle(app string) string {
	if name := map[string]string{"github": "GitHub", "googlecalendar": "Google Calendar", "googledocs": "Google Docs", "googledrive": "Google Drive", "stripe_mcp": "Stripe"}[app]; name != "" {
		return name
	}
	words := strings.Fields(strings.NewReplacer("-", " ", "_", " ").Replace(app))
	for i, w := range words {
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

var connectorPollDelay = 2 * time.Second

func (cc *connectorClient) connect(c *Ctx, app, name, repairID string) error {
	body := map[string]any{"connectors": []string{app}, "reinitiate": repairID != ""}
	if repairID != "" {
		body["connectionId"] = repairID
	} else if name != "" {
		body["alias"] = name
	}
	var reply struct {
		Results []struct{ Connector, ConnectionID, ConnectURL, Status, StatusReason, Instruction string }
	}
	// A connection start cannot be deduplicated. Retry only watcher reads.
	if err := cc.request("POST", cc.gateway+"/v1/connectors/connections", body, &reply); err != nil {
		return err
	}
	if len(reply.Results) != 1 || reply.Results[0].Connector != app {
		return errConnectorResponse
	}
	target := reply.Results[0]
	if target.Status == "initiated" {
		if target.ConnectURL != "" {
			if !validRelayURL(target.ConnectURL) || cc.public(target.ConnectURL) != target.ConnectURL {
				return errConnectorResponse
			}
			fmt.Fprintln(c.Stdout, target.ConnectURL)
			fmt.Fprintln(c.Stdout, "Open this link in your browser to finish.")
		}
		if target.ConnectionID == "" || target.ConnectionID == "." || target.ConnectionID == ".." {
			return errConnectorResponse
		}
		ctx, cancel := context.WithTimeout(cc.ctx, 5*time.Minute)
		defer cancel()
		poll := *cc
		poll.ctx = ctx
		wait := connectorPollDelay
		for ctx.Err() == nil {
			select {
			case <-ctx.Done():
				return errors.New(connectorTitle(app) + " did not finish connecting.")
			case <-time.After(wait):
			}
			var account connectorAccount
			err := poll.request("GET", cc.gateway+"/v1/connectors/accounts/"+url.PathEscape(target.ConnectionID), nil, &account)
			wait = connectorPollDelay
			if err != nil {
				if errors.Is(err, errConnectorSignIn) || errors.Is(err, errConnectorResponse) {
					return err
				}
				var failure *connectorFailure
				if errors.As(err, &failure) {
					if failure.status == 429 {
						wait = failure.wait
					} else if failure.status != 404 && failure.status < 500 {
						return err
					}
				}
				continue
			}
			if account.ConnectionID != target.ConnectionID || account.Connector != app {
				return errConnectorResponse
			}
			if account.Status == "pending" {
				continue
			}
			target.Status = account.Status
			target.StatusReason = cmp.Or(account.StatusReason, target.StatusReason)
			break
		}
	}
	title := connectorTitle(app)
	if target.Status != "active" {
		return errors.New(cmp.Or(target.StatusReason, target.Instruction, title+" did not finish connecting."))
	}
	if name != "" {
		fmt.Fprintf(c.Stdout, "%s account %s is connected. Rename it anytime: hermes connectors rename %s %s --to <new-name>\n", title, cc.public(name), app, cc.public(name))
	} else {
		fmt.Fprintf(c.Stdout, "%s is connected.\n", title)
	}
	return nil
}
