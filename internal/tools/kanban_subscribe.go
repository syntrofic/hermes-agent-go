package tools

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	kb "github.com/syntrofic/hermes-agent-go/internal/kanban"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// Subscription failures are non-fatal. The card is already durable.
func (c *boardCall) autoSubscribe(home string) bool {
	if cfg, err := config.Load(filepath.Join(home, "config.yaml")); err == nil && cfg != nil {
		if section, ok := cfg.M["kanban"].(*pyval.Map); ok && section.M["auto_subscribe_on_create"] == false {
			return false
		}
	}
	get := func(k string) string { return os.Getenv("HERMES_SESSION_" + k) }
	platform, chat := get("PLATFORM"), get("CHAT_ID")
	if platform == "" || chat == "" {
		platform, chat = "tui", get("KEY")
		if chat == "" {
			return false
		}
	}
	profile := get("PROFILE")
	if profile == "" {
		profile = kb.ProfileAuthor()
	}
	thread, chatType := get("THREAD_ID"), get("CHAT_TYPE")
	var mode *string
	if platform == "tui" {
		if db, err := store.OpenReadOnly(filepath.Join(home, "state.db")); err == nil {
			if target := db.ResolveResumeTarget(chat); target != "" {
				chat = target
			}
			db.Close()
		}
	} else {
		mode = optBoardText("notify+wake")
	}
	subscriptions, err := kb.ListNotifySubs(c.db, &c.id)
	if err != nil {
		return false
	}
	for _, sub := range subscriptions {
		if sub.Platform == platform && sub.ChatID == chat && sub.ThreadID == thread {
			return true
		}
	}
	meta := map[string]any{}
	for k, v := range map[string]string{"thread_id": thread, "chat_type": chatType, "scope_id": get("SCOPE_ID"), "parent_chat_id": get("PARENT_CHAT_ID")} {
		if v != "" {
			meta[k] = v
		}
	}
	if strings.EqualFold(platform, "telegram") && thread != "" && nameIn(strings.ToLower(chatType), []string{"dm", "direct", "private"}) {
		meta["telegram_dm_topic_reply_fallback"] = true
		if thread != "1" {
			meta["direct_messages_topic_id"] = thread
		}
		if msg := get("MESSAGE_ID"); msg != "" {
			meta["telegram_reply_to_message_id"] = msg
		}
	}
	return kb.AddNotifySub(c.db, c.id, platform, chat, optBoardText(thread), optBoardText(get("USER_ID")), optBoardText(get("USER_ID_ALT")), optBoardText(chatType), optBoardText(profile), mode, meta) == nil
}
