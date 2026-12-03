package store

import (
	"bytes"
	"database/sql"
)

const displayIndexMissingSQL = `
SELECT 1 FROM messages
 WHERE session_id = ?
   AND (COALESCE(active, 1) = 1 OR COALESCE(compacted, 0) = 1)
   AND (display_order IS NULL OR display_identity IS NULL)
 LIMIT 1`

// EnsureDisplayOrder is official _ensure_display_order: backfill
// display_order / display_identity on a writable store when any DISPLAY
// row is missing a slot. Read-only catalogs leave the rows untouched.
func (db *DB) EnsureDisplayOrder(sessionID string) error {
	if db == nil || sessionID == "" || db.ReadOnly {
		return nil
	}
	var one int
	err := db.SQL.QueryRow(displayIndexMissingSQL, sessionID).Scan(&one)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	return db.reconcileDisplayOrders(sessionID)
}

func (db *DB) reconcileDisplayOrders(sessionID string) error {
	rows, err := db.SQL.Query(`
SELECT id, session_id, role, content, timestamp, tool_call_id, tool_name, tool_calls,
       COALESCE(display_kind, ''), COALESCE(display_metadata, ''),
       COALESCE(_compressed_summary, 0), COALESCE(active, 1), COALESCE(compacted, 0),
       COALESCE(message_uid, ''), COALESCE(absorbed_message_uids, ''), display_order, display_identity
FROM messages
WHERE session_id = ?
  AND (COALESCE(active, 1) = 1 OR COALESCE(compacted, 0) = 1)
ORDER BY id`, sessionID)
	if err != nil {
		return err
	}
	defer rows.Close()
	type rec struct {
		m     Message
		order sql.NullInt64
		ident []byte
	}
	var list []rec
	for rows.Next() {
		var r rec
		var content, tcid, tname, tcalls, dkind, dmeta *string
		var compressed, active, compacted int
		if err := rows.Scan(&r.m.ID, &r.m.SessionID, &r.m.Role, &content, &r.m.Timestamp, &tcid, &tname, &tcalls,
			&dkind, &dmeta, &compressed, &active, &compacted,
			&r.m.MessageUID, &r.m.AbsorbedUIDs, &r.order, &r.ident); err != nil {
			return err
		}
		r.m.Content = deref(content)
		r.m.ToolCallID = deref(tcid)
		r.m.ToolName = deref(tname)
		r.m.ToolCalls = deref(tcalls)
		r.m.DisplayKind = deref(dkind)
		r.m.DisplayMetadata = deref(dmeta)
		r.m.CompressedSummary = compressed != 0
		r.m.Active = active != 0
		r.m.Compacted = compacted != 0
		if r.order.Valid {
			r.m.DisplayOrder = r.order.Int64
			r.m.HasDisplayOrder = true
		}
		r.m.DisplayIdentity = r.ident
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	firstID := map[string]int64{}
	firstByUID := map[string][]byte{}
	tx, err := db.SQL.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`UPDATE messages SET display_order = ?, display_identity = ? WHERE id = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range list {
		ident := foldSummaryCarrierIdentity(r.m, displayIdentity(displayDedupeKeyOfficial(r.m)), firstByUID)
		var kept *int64
		if r.m.HasDisplayOrder && bytes.Equal(r.ident, ident) {
			v := r.m.DisplayOrder
			kept = &v
		}
		mapKey := fmtHex(ident)
		order, ok := firstID[mapKey]
		if !ok {
			if kept != nil {
				order = *kept
			} else {
				order = r.m.ID
			}
			firstID[mapKey] = order
		}
		if !r.m.HasDisplayOrder || r.m.DisplayOrder != order || !bytes.Equal(r.ident, ident) {
			if _, err := stmt.Exec(order, ident, r.m.ID); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func fmtHex(b []byte) string {
	const hex = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, v := range b {
		out[i*2] = hex[v>>4]
		out[i*2+1] = hex[v&0x0f]
	}
	return string(out)
}
