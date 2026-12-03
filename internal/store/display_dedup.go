package store

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

func isModelOnly(m Message) bool {
	raw := strings.TrimSpace(m.DisplayMetadata)
	if raw == "" {
		return false
	}
	var meta map[string]any
	if json.Unmarshal([]byte(raw), &meta) != nil || meta == nil {
		return false
	}
	switch v := meta["model_only"].(type) {
	case bool:
		return v
	case float64:
		return v != 0
	case string:
		return v == "1" || strings.EqualFold(v, "true")
	default:
		return false
	}
}

func laterToolCopyIDs(rows []Message) map[int64]struct{} {
	type owner struct {
		session string
		uid     string
		ts      float64
	}
	firstSlot := map[owner]int64{}
	var candidates []Message
	for _, row := range rows {
		if row.Role != "tool" {
			continue
		}
		if !row.Active && !row.Compacted {
			continue
		}
		candidates = append(candidates, row)
		if row.MessageUID != "" && row.HasDisplayOrder && !row.Active && !isModelOnly(row) {
			key := owner{row.SessionID, row.MessageUID, row.Timestamp}
			if cur, ok := firstSlot[key]; !ok || row.DisplayOrder < cur {
				firstSlot[key] = row.DisplayOrder
			}
		}
	}
	out := map[int64]struct{}{}
	for _, row := range candidates {
		if row.MessageUID == "" || !row.HasDisplayOrder {
			continue
		}
		if slot, ok := firstSlot[owner{row.SessionID, row.MessageUID, row.Timestamp}]; ok && slot < row.DisplayOrder {
			out[row.ID] = struct{}{}
		}
	}
	return out
}

func displayDedupeKey(m Message) string {
	if key, ok := stableToolKey(m); ok {
		return key
	}
	return fmt.Sprintf("%s\x1f%s\x1f%s\x1f%s\x1f%s\x1f%s",
		m.Role, m.Content, formatTS(m.Timestamp), m.ToolCallID, m.ToolCalls, m.ToolName)
}

func formatTS(ts float64) string {
	return strconv.FormatFloat(ts, 'g', -1, 64)
}

func stableToolKey(m Message) (string, bool) {
	if m.Role != "assistant" || strings.TrimSpace(m.ToolCalls) == "" {
		return "", false
	}
	var calls []map[string]any
	if json.Unmarshal([]byte(m.ToolCalls), &calls) != nil || len(calls) == 0 {
		return "", false
	}
	ids := make([]string, 0, len(calls))
	for _, tc := range calls {
		id := firstCallID(tc)
		if id == "" {
			return "", false
		}
		ids = append(ids, id)
	}
	return fmt.Sprintf("assistant\x1f\x1f%s\x1f%s\x1f%s\x1f%s",
		formatTS(m.Timestamp), m.ToolCallID, strings.Join(ids, ","), m.ToolName), true
}

func firstCallID(tc map[string]any) string {
	for _, k := range []string{"id", "call_id", "tool_call_id"} {
		if s, ok := tc[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func absorbedUIDs(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var list []string
	if json.Unmarshal([]byte(raw), &list) == nil {
		return list
	}
	return nil
}

func copyIdentities(m Message, key string) []string {
	ids := []string{"key:" + key}
	if m.MessageUID != "" {
		ids = append(ids, "uid:"+m.MessageUID)
	}
	for _, u := range absorbedUIDs(m.AbsorbedUIDs) {
		if u != "" {
			ids = append(ids, "uid:"+u)
		}
	}
	return ids
}

// dedupeDisplayGenerations is official _dedupe_display_generations for a
// single-session DISPLAY page: skip later tool copies, fold a compaction
// summary carrier onto its first message_uid, prefer the live row then the
// newest, hide a message whose newest copy is removed, and order by the
// first durable row. User-handoff live-view rewriting and in-flight
// restatement folding stay leftover.
func dedupeDisplayGenerations(rows []Message) []Message {
	later := laterToolCopyIDs(rows)
	type seenRow struct {
		msg     Message
		active  int
		ident   []string
		firstID int64
	}
	seen := map[string]*seenRow{}
	firstByUID := map[string]string{}
	removed := map[string]bool{}
	hasRemoved := false
	for _, row := range rows {
		gone := !row.Active && !row.Compacted
		if gone {
			hasRemoved = true
		}
		// Official: last write wins in id order, so a later live copy unhides.
		for _, id := range copyIdentities(row, displayDedupeKey(row)) {
			removed[id] = gone
		}
		if gone {
			continue
		}
		if isModelOnly(row) {
			continue
		}
		if _, skip := later[row.ID]; skip {
			continue
		}
		key := displayDedupeKey(row)
		if row.MessageUID != "" {
			if row.CompressedSummary {
				if first, ok := firstByUID[row.MessageUID]; ok {
					key = first
				}
			} else {
				if _, ok := firstByUID[row.MessageUID]; !ok {
					firstByUID[row.MessageUID] = key
				}
			}
		}
		cur, ok := seen[key]
		active := 0
		if row.Active {
			active = 1
		}
		if !ok {
			seen[key] = &seenRow{msg: row, active: active, ident: copyIdentities(row, key), firstID: row.ID}
			continue
		}
		if active > cur.active || (active == cur.active && row.ID > cur.msg.ID) {
			cur.msg = row
			cur.active = active
			cur.ident = copyIdentities(row, key)
		}
		if row.ID < cur.firstID {
			cur.firstID = row.ID
		}
	}
	keys := make([]string, 0, len(seen))
	for key, cur := range seen {
		if hasRemoved {
			hidden := false
			for _, id := range cur.ident {
				if removed[id] {
					hidden = true
					break
				}
			}
			if hidden {
				continue
			}
		}
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		return seen[keys[i]].firstID < seen[keys[j]].firstID
	})
	out := make([]Message, 0, len(keys))
	for _, key := range keys {
		out = append(out, seen[key].msg)
	}
	return out
}
