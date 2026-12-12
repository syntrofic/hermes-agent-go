package server

import (
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/oauth"
)

// This is a read-only view. The journal also contains live anonymous
// grants awaiting transfer, so the wire format must use an allowlist.
func dashboardHandoff(root string) map[string]any {
	doc := dashboardReadRecord(oauth.GuestHandoffPath())
	records, _ := doc["records"].(map[string]any)
	profile := oauth.GuestHandoffProfile(root)
	var row map[string]any
	var latest string
	for _, v := range records {
		m, _ := v.(map[string]any)
		profiles, _ := m["profiles"].([]any)
		stamp, _ := m["updated_at"].(string)
		if slices.Contains(profiles, any(profile)) && (row == nil || stamp > latest) {
			row, latest = m, stamp
		}
	}
	if row == nil {
		return map[string]any{"state": "idle", "lines": []string{}}
	}
	res, _ := row["result"].(map[string]any)
	secret, _ := row["anon_token"].(string)
	public := func(value any) any {
		v, ok := value.(string)
		if !ok || secret != "" && strings.Contains(v, secret) {
			return nil
		}
		return v
	}
	list := func(key string) []string {
		values, _ := res[key].([]any)
		out := []string{}
		for _, v := range values {
			if s, ok := public(v).(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	next, _ := row["next_attempt_at"].(float64)
	delay := max(0, int(next-float64(time.Now().UnixNano())/1e9))
	view := map[string]any{
		"state": public(row["state"]), "account_email": public(res["account_email"]), "connectors_kind": public(res["connectors_kind"]),
		"moved_toolkits": list("moved_toolkits"), "dropped_toolkits": list("dropped_toolkits"),
		"probably_moved": row["probably_moved"] == true, "error": public(row["error"]), "retry_after": delay, "updated_at": public(row["updated_at"]),
	}
	view["lines"] = dashboardHandoffLines(view)
	return view
}

func dashboardHandoffApps(slugs []string) string {
	titles := map[string]string{"github": "GitHub", "gmail": "Gmail", "googlecalendar": "Google Calendar", "googledocs": "Google Docs", "googledrive": "Google Drive", "stripe_mcp": "Stripe"}
	names := make([]string, 0, len(slugs))
	for _, slug := range slugs {
		if title := titles[strings.ToLower(strings.TrimSpace(slug))]; title != "" {
			names = append(names, title)
			continue
		}
		words := strings.Fields(strings.NewReplacer("-", " ", "_", " ").Replace(slug))
		for i, word := range words {
			r := []rune(word)
			r[0] = unicode.ToUpper(r[0])
			words[i] = string(r)
		}
		names = append(names, strings.Join(words, " "))
	}
	return strings.Join(names, ", ")
}

func dashboardHandoffLines(view map[string]any) []string {
	switch view["state"] {
	case "pending", "retrying":
		return []string{"Moving your free-tier apps to this account; Hermes keeps trying in the background."}
	case "failed":
		detail := map[any]string{"account_locked": " This Nous account is locked.", "client_not_allowed": " This sign-in can't receive them. Sign in again with `hermes auth add nous`."}
		return []string{"Your free-tier apps could not be moved." + detail[view["error"]]}
	case "gone":
		if view["probably_moved"] == true {
			return []string{"Your free-tier apps were probably moved already."}
		}
		return []string{"Nothing left to move from the free tier."}
	case "claimed":
		where, _ := view["account_email"].(string)
		if where == "" {
			where = "your account"
		}
		lines := []string{}
		switch view["connectors_kind"] {
		case "conflict":
			lines = append(lines, where+" already had its own apps, so the free-tier apps stayed behind.")
		case "moved", "swapped", "none":
			if moved := dashboardHandoffApps(view["moved_toolkits"].([]string)); moved != "" && view["connectors_kind"] != "none" {
				lines = append(lines, "Your apps moved to "+where+": "+moved+".")
			} else {
				lines = append(lines, "There were no free-tier apps to move.")
			}
		default:
			lines = append(lines, "Any free-tier apps are in this account now.")
		}
		if dropped := dashboardHandoffApps(view["dropped_toolkits"].([]string)); dropped != "" {
			lines = append(lines, "Reconnect in "+where+": "+dropped+".")
		}
		return lines
	}
	return []string{}
}

func handleDashboardHandoff(w http.ResponseWriter, r *http.Request, scope dashboardScope) {
	since := r.URL.Query().Get("since")
	deadline := time.Now().Add(dashboardOAuthWait(r))
	for {
		status := dashboardHandoff(scope.Home)
		left := time.Until(deadline)
		if !r.URL.Query().Has("since") || status["updated_at"] != since || left <= 0 {
			writeJSON(w, 200, status)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(min(left, time.Second)):
		}
	}
}
