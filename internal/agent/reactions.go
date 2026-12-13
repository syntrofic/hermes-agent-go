package agent

import (
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// reactionNotes consumes user tapbacks for one model turn. The notes prefix
// only the API input and never rewrite the durable transcript.
func reactionNotes(sessionID, profile string) string {
	if sessionID == "" || profile == "" {
		return ""
	}
	cfg, err := config.LoadUser(filepath.Join(profile, "config.yaml"))
	if err != nil || !cfgBool(cfg.M["display"], "message_reactions", false) {
		return ""
	}
	db, err := store.Open(store.DefaultPath(profile))
	if err != nil {
		return ""
	}
	defer db.Close()
	pending, err := db.TakeUnseenReactions(sessionID, "user")
	if err != nil {
		return ""
	}
	notes := make([]string, 0, len(pending))
	for _, entry := range pending {
		snippet := strings.ReplaceAll(strings.TrimSpace(entry.Text), "\n", " ")
		if len([]rune(snippet)) > 120 {
			snippet = string([]rune(snippet)[:120]) + "…"
		}
		whose := "their own"
		if entry.Role != "user" {
			whose = "your"
		}
		if snippet != "" {
			notes = append(notes, "[The user reacted "+entry.Emoji+" to "+whose+` message: "`+snippet+`"]`)
		} else {
			notes = append(notes, "[The user reacted "+entry.Emoji+" to "+whose+" earlier message]")
		}
	}
	return strings.Join(notes, "\n")
}

func cfgBool(section any, key string, fallback bool) bool {
	m, ok := section.(interface{ Get(string) (any, bool) })
	if !ok {
		return fallback
	}
	value, ok := m.Get(key)
	if !ok {
		return fallback
	}
	switch v := value.(type) {
	case bool:
		return v
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "yes", "on":
			return true
		}
		return false
	case int:
		return v != 0
	case int64:
		return v != 0
	case float64:
		return v != 0
	default:
		return false
	}
}
