package cli

import (
	"context"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"strings"
)

func noteGuestReplacement(previous *pyval.Map) error {
	return oauth.NoteGuestReplacement(home.Dir(), previous)
}

func drainGuestHandoffs(state *pyval.Map) ([]string, error) {
	rows, err := oauth.DrainGuestHandoffs(context.Background(), home.Dir(), authNousPortal, authGrantClient().Transport, state)
	var lines []string
	for _, row := range rows {
		for _, line := range guestResultLines(row) {
			lines = append(lines, authPublic(state, line))
		}
	}
	return lines, err
}

func guestResultLines(row *pyval.Map) []string {
	switch authString(row, "state") {
	case "pending", "retrying":
		return []string{"Moving your free-tier apps to this account. Run `hermes auth upgrade` again to retry."}
	case "failed":
		return []string{"Your free-tier apps could not be moved."}
	case "gone":
		if row.M["probably_moved"] == true {
			return []string{"Your free-tier apps were probably moved already."}
		}
		return []string{"Nothing left to move from the free tier."}
	case "claimed":
		result, _ := row.M["result"].(*pyval.Map)
		if result == nil {
			return nil
		}
		where := authString(result, "account_email")
		if where == "" {
			where = "your account"
		}
		var lines []string
		list := func(key string) string {
			values, _ := result.M[key].([]any)
			var names []string
			for _, v := range values {
				if s, ok := v.(string); ok && s != "" {
					names = append(names, s)
				}
			}
			return strings.Join(names, ", ")
		}
		switch authString(result, "connectors_kind") {
		case "conflict":
			lines = []string{where + " already had its own apps, so the free-tier apps stayed behind."}
		case "moved", "swapped", "none":
			if names := list("moved_toolkits"); names != "" {
				lines = []string{"Your apps moved to " + where + ": " + names + "."}
			} else {
				lines = []string{"There were no free-tier apps to move."}
			}
		default:
			lines = []string{"Any free-tier apps are in this account now."}
		}
		if names := list("dropped_toolkits"); names != "" {
			lines = append(lines, "Reconnect in "+where+": "+names+".")
		}
		return lines
	}
	return nil
}
