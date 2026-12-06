package kanban

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

var notifyDeliveryModes = map[string]bool{
	"notify": true, "notify+wake": true, "wake": true,
}

func subKey(taskID, platform, chatID string, threadID *string) (string, string, string, string) {
	thr := ""
	if threadID != nil {
		thr = *threadID
	}
	return taskID, platform, chatID, thr
}

func encodeNotifyMeta(meta map[string]any) *string {
	if len(meta) == 0 {
		return nil
	}
	clean := map[string]any{}
	for k, v := range meta {
		if v == nil {
			continue
		}
		switch v.(type) {
		case string, int, int64, float64, bool:
			clean[k] = v
		}
	}
	if len(clean) == 0 {
		return nil
	}
	b, err := json.Marshal(clean)
	if err != nil {
		return nil
	}
	// match official separators=(",", ":") + sort_keys
	var tmp map[string]any
	_ = json.Unmarshal(b, &tmp)
	b2, err := jsonMarshalNoHTMLSorted(tmp)
	if err != nil {
		s := string(b)
		return &s
	}
	s := string(b2)
	return &s
}

func jsonMarshalNoHTMLSorted(v map[string]any) ([]byte, error) {
	// compact + sorted keys via encoding/json default map sort
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return b, nil
}

func decodeNotifyMeta(raw sql.NullString) map[string]any {
	if !raw.Valid || raw.String == "" {
		return map[string]any{}
	}
	var data any
	if err := json.Unmarshal([]byte(raw.String), &data); err != nil {
		return map[string]any{}
	}
	m, ok := data.(map[string]any)
	if !ok {
		return map[string]any{}
	}
	out := map[string]any{}
	for k, v := range m {
		switch v.(type) {
		case string, float64, bool, int, int64:
			out[k] = v
		}
	}
	return out
}

// NotifySub is one kanban_notify_subs row for CLI list/json.
type NotifySub struct {
	TaskID            string         `json:"task_id"`
	Platform          string         `json:"platform"`
	ChatID            string         `json:"chat_id"`
	ThreadID          string         `json:"thread_id"`
	UserID            *string        `json:"user_id"`
	UserIDAlt         *string        `json:"user_id_alt"`
	ChatType          *string        `json:"chat_type"`
	NotifierProfile   *string        `json:"notifier_profile"`
	DeliveryMode      string         `json:"delivery_mode"`
	DeliveryMetadata  map[string]any `json:"delivery_metadata"`
	CreatedAt         int64          `json:"created_at"`
	LastEventID       int64          `json:"last_event_id"`
	LastPingEventID   int64          `json:"last_ping_event_id"`
}

// AddNotifySub is official add_notify_sub (CLI path).
func AddNotifySub(db *sql.DB, taskID, platform, chatID string, threadID, userID, userIDAlt, chatType, notifierProfile, deliveryMode *string, deliveryMetadata map[string]any) error {
	var validMode *string
	if deliveryMode != nil && notifyDeliveryModes[*deliveryMode] {
		validMode = deliveryMode
	}
	insertMode := "notify"
	if validMode != nil {
		insertMode = *validMode
	} else if platform == "api_server" {
		insertMode = "notify+wake"
	}
	keyTask, keyPlat, keyChat, keyThr := subKey(taskID, platform, chatID, threadID)
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var existingMeta sql.NullString
	_ = tx.QueryRow(`SELECT delivery_metadata FROM kanban_notify_subs
		WHERE task_id = ? AND platform = ? AND chat_id = ? AND thread_id = ?`,
		keyTask, keyPlat, keyChat, keyThr).Scan(&existingMeta)
	merged := decodeNotifyMeta(existingMeta)
	for k, v := range deliveryMetadata {
		merged[k] = v
	}
	if chatType != nil && *chatType != "" {
		merged["chat_type"] = *chatType
	}
	metaJSON := encodeNotifyMeta(merged)

	ct := "dm"
	if chatType != nil && *chatType != "" {
		ct = *chatType
	}
	_, err = tx.Exec(`
		INSERT OR IGNORE INTO kanban_notify_subs
			(task_id, platform, chat_id, thread_id, user_id, user_id_alt,
			 chat_type, notifier_profile, delivery_mode, delivery_metadata,
			 created_at, last_event_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?,
			COALESCE((SELECT MAX(id) FROM task_events WHERE task_id = ?), 0))`,
		keyTask, keyPlat, keyChat, keyThr, ptrStr(userID), ptrStr(userIDAlt), ct,
		ptrStr(notifierProfile), insertMode, ptrStr(metaJSON), nowUnix(), taskID,
	)
	if err != nil {
		return err
	}
	type colUpd struct {
		col, val string
		fillOnly bool
	}
	upds := []colUpd{}
	if chatType != nil && *chatType != "" {
		upds = append(upds, colUpd{"chat_type", *chatType, false})
	}
	if userID != nil && *userID != "" {
		upds = append(upds, colUpd{"user_id", *userID, true})
	}
	if userIDAlt != nil && *userIDAlt != "" {
		upds = append(upds, colUpd{"user_id_alt", *userIDAlt, true})
	}
	if notifierProfile != nil && *notifierProfile != "" {
		upds = append(upds, colUpd{"notifier_profile", *notifierProfile, true})
	}
	if validMode != nil {
		upds = append(upds, colUpd{"delivery_mode", *validMode, false})
	}
	if metaJSON != nil {
		upds = append(upds, colUpd{"delivery_metadata", *metaJSON, false})
	}
	for _, u := range upds {
		q := fmt.Sprintf(`UPDATE kanban_notify_subs SET %s = ? WHERE task_id = ? AND platform = ? AND chat_id = ? AND thread_id = ?`, u.col)
		if u.fillOnly {
			q += fmt.Sprintf(` AND (%s IS NULL OR %s = '')`, u.col, u.col)
		}
		if _, err := tx.Exec(q, u.val, keyTask, keyPlat, keyChat, keyThr); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListNotifySubs is official list_notify_subs (no profile filter — CLI path).
func ListNotifySubs(db *sql.DB, taskID *string) ([]NotifySub, error) {
	q := `SELECT task_id, platform, chat_id, thread_id, user_id, user_id_alt, chat_type,
		notifier_profile, delivery_mode, delivery_metadata, created_at, last_event_id, last_ping_event_id
		FROM kanban_notify_subs`
	var args []any
	if taskID != nil {
		q += ` WHERE task_id = ?`
		args = append(args, *taskID)
	}
	q += ` ORDER BY task_id, platform, chat_id, thread_id`
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NotifySub
	for rows.Next() {
		var s NotifySub
		var userID, userAlt, chatType, notifier, meta sql.NullString
		if err := rows.Scan(&s.TaskID, &s.Platform, &s.ChatID, &s.ThreadID, &userID, &userAlt, &chatType,
			&notifier, &s.DeliveryMode, &meta, &s.CreatedAt, &s.LastEventID, &s.LastPingEventID); err != nil {
			return nil, err
		}
		s.UserID = scanNullString(userID)
		s.UserIDAlt = scanNullString(userAlt)
		s.ChatType = scanNullString(chatType)
		s.NotifierProfile = scanNullString(notifier)
		s.DeliveryMetadata = decodeNotifyMeta(meta)
		out = append(out, s)
	}
	return out, rows.Err()
}

// RemoveNotifySub is official remove_notify_sub.
func RemoveNotifySub(db *sql.DB, taskID, platform, chatID string, threadID *string) (bool, error) {
	keyTask, keyPlat, keyChat, keyThr := subKey(taskID, platform, chatID, threadID)
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM kanban_notify_subs WHERE task_id = ? AND platform = ? AND chat_id = ? AND thread_id = ?`,
		keyTask, keyPlat, keyChat, keyThr)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return n > 0, nil
}

// ResolveSubscribeThread mirrors official resolve_subscribe_thread (no session env → infer from existing).
// Returns thread id pointer (nil = root) and optional stderr note.
func ResolveSubscribeThread(db *sql.DB, taskID, platform, chatID string, threadID *string, chatType *string) (*string, string) {
	if threadID != nil {
		return threadID, ""
	}
	subs, err := ListNotifySubs(db, &taskID)
	if err != nil {
		return nil, ""
	}
	var threads []string
	for _, s := range subs {
		if strings.EqualFold(s.Platform, platform) && s.ChatID == chatID && s.ThreadID != "" {
			threads = append(threads, s.ThreadID)
		}
	}
	for i := 1; i < len(threads); i++ {
		for j := i; j > 0 && threads[j] < threads[j-1]; j-- {
			threads[j], threads[j-1] = threads[j-1], threads[j]
		}
	}
	if len(threads) > 0 {
		note := fmt.Sprintf("(no --thread-id given; inherited thread_id=%s from this task's existing %s:%s subscription", threads[0], platform, chatID)
		if len(threads) > 1 {
			note += fmt.Sprintf(" (others: %s; pass --thread-id to choose)", strings.Join(threads[1:], ", "))
		}
		note += ")"
		t := threads[0]
		return &t, note
	}
	if strings.EqualFold(platform, "telegram") && (chatType == nil || *chatType == "" || *chatType == "dm") {
		return nil, "warning: no --thread-id given and none to infer; the completion ping will go to the chat's DM root, not a topic"
	}
	return nil, ""
}

// ResolveUnsubscribeThread mirrors official resolve_unsubscribe_thread (no session).
func ResolveUnsubscribeThread(db *sql.DB, taskID, platform, chatID string, threadID *string) *string {
	if threadID != nil {
		return threadID
	}
	subs, _ := ListNotifySubs(db, &taskID)
	var threads []*string
	hasRoot := false
	for _, s := range subs {
		if !strings.EqualFold(s.Platform, platform) || s.ChatID != chatID {
			continue
		}
		if s.ThreadID == "" {
			hasRoot = true
			threads = append(threads, nil)
		} else {
			t := s.ThreadID
			threads = append(threads, &t)
		}
	}
	if hasRoot {
		return nil
	}
	if len(threads) == 1 {
		return threads[0]
	}
	return nil
}
