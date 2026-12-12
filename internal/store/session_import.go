package store

import (
	"database/sql"
	"encoding/json"
	"os/user"
	"runtime"
	"strings"
)

type ImportedTurn struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

const legacySources = "acp cli desktop gui oneshot tool tui"
const excludedLegacySources = "a2a api_server batch bot_room cron curator homeassistant import kanban local recovered subagent unknown webhook webui a2a-platform bluebubbles bluebubbles-platform buzz buzz-platform discord discord-platform email email-platform google_chat google_chat-platform irc irc-platform line line-platform matrix matrix-platform mattermost mattermost-platform msgraph_webhook ntfy ntfy-platform photon photon-platform raft raft-platform relay signal signal-platform simplex simplex-platform slack slack-platform sms sms-platform teams teams-platform telegram telegram-platform whatsapp whatsapp-platform whatsapp_cloud whatsapp_cloud-platform"
const legacyBindingPrefix = "gateway.local_legacy.v1:"

func legacyClientSource(source string) bool {
	return strings.TrimSpace(source) != "" && !strings.ContainsAny(source, " \n\t") && !strings.Contains(" "+excludedLegacySources+" ", " "+source+" ")
}

func legacyLogin(source, stamp, host string) bool {
	if stamp == "" || host != "" && stamp == host || source == "desktop" && strings.HasPrefix(stamp, "nous:") {
		return true
	}
	provider, uid, ok := strings.Cut(stamp, ":")
	if !ok {
		return false
	}
	if raw, encoded := strings.CutPrefix(stamp, "auth:v1:"); encoded {
		var parts []string
		if json.Unmarshal([]byte(raw), &parts) != nil || len(parts) != 3 {
			return false
		}
		provider, uid = parts[0], parts[2]
	} else if provider == "nous" {
		return false
	}
	if strings.TrimSpace(uid) == "" {
		return false
	}
	switch provider {
	case "basic", "nous", "self-hosted", "server-internal", "session-token":
		return true
	case "local":
		return host != "" && strings.TrimSpace(uid) == host
	}
	return false
}

// AdoptableSessions is a read-only discovery pass. The gateway always
// reauthorizes every offered row before attaching its first local receipt.
func (db *DB) AdoptableSessions() ([]Session, error) {
	owner, _ := db.profileOwner().(string)
	if owner == "" {
		owner = "default"
	}
	host := ""
	if u, err := user.Current(); err == nil {
		host = "uid:" + u.Uid
		if runtime.GOOS == "windows" {
			host = "sid:" + u.Uid
		}
	}
	tx, err := db.beginRead()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT id,source,COALESCE(session_key,''),COALESCE(chat_id,''),COALESCE(origin_json,''),COALESCE(user_id,''),COALESCE(profile_name,'') FROM sessions ORDER BY started_at,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id, source, key, chat, origin, stamp, profile string
		if err = rows.Scan(&id, &source, &key, &chat, &origin, &stamp, &profile); err != nil {
			return nil, err
		}
		if strings.Contains(" "+legacySources+" ", " "+source+" ") || legacyClientSource(source) && key == "" && chat == "" && origin == "" {
			ids = append(ids, id)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var result []Session
	for _, id := range ids {
		tip, _, err := resumeTip(tx, id)
		if err != nil {
			return nil, err
		}
		if seen[tip] {
			continue
		}
		seen[tip] = true
		var source, key, chat, origin, stamp, profile string
		err = tx.QueryRow(`SELECT source,COALESCE(session_key,''),COALESCE(chat_id,''),COALESCE(origin_json,''),COALESCE(user_id,''),COALESCE(profile_name,'')
          FROM sessions WHERE id=? AND NOT EXISTS(SELECT 1 FROM state_meta WHERE key IN (?,?))`, tip, localPolicyPrefix+tip, legacyBindingPrefix+tip).Scan(&source, &key, &chat, &origin, &stamp, &profile)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !legacyClientSource(source) || key != "" || chat != "" || origin != "" || profile != "" && profile != owner || !legacyLogin(source, stamp, host) {
			continue
		}
		result = append(result, Session{ID: tip, Source: source})
	}
	return result, tx.Commit()
}
