package tuigateway

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// Resolve the selected user turn from storage under the same exclusive lease
// used by prompt.submit. Never infer a destructive boundary from a UI offset.
func rewindCommand(id any, session *liveSession, name, arg string) any {
	if session == nil {
		return Err(id, 4001, "no active session to "+name)
	}
	liveMu.Lock()
	if liveByRuntime[session.RuntimeID] != session || session.authoritative {
		liveMu.Unlock()
		return Err(id, 4001, "session not found")
	}
	key, profile := session.SessionKey, session.ProfileHome
	if session.Running {
		liveMu.Unlock()
		return Err(id, 4009, "session busy — Hermes is still replying. Stop the current reply first (Stop button, or Ctrl+C in a terminal), then run /"+name+".")
	}
	if name == "retry" && len(session.AttachedImages) > 0 {
		liveMu.Unlock()
		return Err(id, 4018, "retry cannot safely reconstruct or combine attached media")
	}
	if key == "" {
		liveMu.Unlock()
		return Err(id, 4001, "no session key for "+name)
	}
	count := 1
	if f := strings.Fields(arg); name == "undo" && len(f) > 0 {
		n, err := strconv.Atoi(f[0])
		if err != nil {
			liveMu.Unlock()
			return Err(id, 4004, "undo: invalid count '"+strings.TrimSpace(arg)+"' — use /undo or /undo N")
		}
		count = max(1, n)
	}
	isEmpty := len(session.History) == 0
	session.Running = true
	liveMu.Unlock()
	var history []any
	defer func() { finishLegacy(session, history) }()
	empty := func() any {
		if name == "retry" {
			return Err(id, 4018, "no previous user message to retry")
		}
		return Err(id, 4018, "no user messages to undo")
	}
	if isEmpty {
		return empty()
	}
	if profile == "" {
		profile = hermesHomeDir()
	}
	db, err := store.Open(store.DefaultPath(profile))
	if err != nil {
		return Err(id, 5008, name+": "+err.Error())
	}
	defer db.Close()
	turn, err := db.BeginResumeTurn(key)
	if err != nil {
		return Err(id, 4009, "session busy")
	}
	defer turn.Release()
	rows, err := db.ListDisplayMessages(key)
	if err != nil {
		return Err(id, 5008, name+": "+err.Error())
	}
	var users []store.Message
	for _, m := range rows {
		if m.Active && m.Role == "user" && !m.CompressedSummary && m.DisplayKind != "hidden" && m.DisplayKind != "steer" {
			users = append(users, m)
		}
	}
	if len(users) == 0 {
		return empty()
	}
	count = min(count, len(users))
	target := users[len(users)-count]
	text := target.Content
	if name == "retry" {
		if strings.TrimSpace(text) == "" {
			return Err(id, 4018, "retry found no text to send")
		}
		if strings.Contains(text, "[User attached image:") || strings.Contains(text, "[User attached PDF:") || strings.Contains(text, `"type":"image_url"`) {
			return Err(id, 4018, "retry does not support media or unknown content parts")
		}
	}
	removed, err := turn.Rewind(store.RewindTarget{RowID: target.ID, AllowEmpty: true, AllowDeep: true})
	if err != nil {
		return Err(id, 5008, name+": "+err.Error())
	}
	history, err = displayHistory(db, key)
	if err != nil {
		return Err(id, 5008, name+": "+err.Error())
	}
	if name == "retry" {
		return OK(id, map[string]any{"type": "send", "message": text})
	}
	word := "turn"
	if count != 1 {
		word = "turns"
	}
	notice := fmt.Sprintf("↶ Undid %d %s (%d message(s)). Edit and resubmit, or send a new message.", count, word, removed)
	return OK(id, map[string]any{"type": "prefill", "message": text, "notice": notice})
}
