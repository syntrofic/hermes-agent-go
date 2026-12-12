package store

import (
	"database/sql"
	"errors"
	"os"
	"sort"
)

// DashboardBulkDelete counts selected rows, not physical rows. A single
// writer transaction expands compression branches and checks all leases
// before any transcript is removed.
func (db *DB) DashboardBulkDelete(ids []string) (int, []string, error) {
	skipped := []string{}
	deleted := 0
	err := db.withWrite(func(tx *sql.Tx) error {
		selected := map[string]bool{}
		eligible := map[string]bool{}
		targets := []string{}
		for _, id := range ids {
			if id == "" || selected[id] {
				continue
			}
			selected[id] = true
			var n int
			if err := tx.QueryRow("SELECT 1 FROM sessions WHERE id=?", id).Scan(&n); errors.Is(err, sql.ErrNoRows) {
				continue
			} else if err != nil {
				return err
			}
			// Start the descent at *every* ancestor. Starting it at only the
			// selected tip would leave stale sibling continuations behind.
			edge := " WHERE parent.end_reason='compression' " + nonContinuationChildSQL("child.", "parent.id")
			q := `WITH RECURSIVE lineage(id) AS (
   SELECT ? UNION
   SELECT parent.id FROM lineage l JOIN sessions child ON child.id=l.id
      JOIN sessions parent ON parent.id=child.parent_session_id ` + edge + `
   UNION
   SELECT child.id FROM lineage l JOIN sessions parent ON parent.id=l.id
      JOIN sessions child ON child.parent_session_id=parent.id ` + edge + `) SELECT id FROM lineage`
			rows, err := tx.Query(q, id)
			if err != nil {
				return err
			}
			scope, err := dashboardIDs(rows)
			if err != nil {
				return err
			}
			for _, sid := range append([]string(nil), scope...) {
				members := ownedLineageIDsTx(tx, sid)
				for _, m := range members {
					if !containsStr(scope, m) {
						scope = append(scope, m)
					}
				}
			}
			delegates, err := collectDelegateChildIDsTx(tx, scope)
			if err != nil {
				return err
			}
			scope = append(scope, delegates...)
			guarded, err := guardedTx(tx, scope)
			if err != nil {
				return err
			}
			if guarded {
				skipped = append(skipped, id)
				continue
			}
			deleted++
			for _, sid := range scope {
				if !eligible[sid] {
					targets = append(targets, sid)
					eligible[sid] = true
				}
			}
		}
		if len(targets) == 0 {
			return nil
		}
		if err := retireSessionsTx(tx, targets); err != nil {
			return err
		}
		return deleteDashboardRows(tx, targets)
	})
	sort.Strings(skipped)
	if err != nil {
		return 0, nil, err
	}
	return deleted, skipped, nil
}
func dashboardIDs(rows *sql.Rows) ([]string, error) {
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
func deleteDashboardRows(tx *sql.Tx, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		for _, q := range []string{
			"UPDATE sessions SET parent_session_id=NULL WHERE parent_session_id=?",
			"DELETE FROM messages WHERE session_id=?",
			"DELETE FROM sessions WHERE id=?",
		} {
			if _, e := tx.Exec(q, id); e != nil {
				return e
			}
		}
	}
	_, e := tx.Exec("DELETE FROM system_prompts WHERE NOT EXISTS (SELECT 1 FROM sessions WHERE sessions.system_prompt_hash=system_prompts.hash) AND NOT EXISTS (SELECT 1 FROM sessions WHERE sessions.tool_names=system_prompts.hash)")
	return e
}
func (db *DB) DashboardDeleteEmpty() ([]string, error) {
	var removed []string
	err := db.withWrite(func(tx *sql.Tx) error {
		rows, e := tx.Query("SELECT id FROM sessions WHERE " + emptyDashboardFilter + " ORDER BY id")
		if e != nil {
			return e
		}
		ids, e := dashboardIDs(rows)
		if e != nil {
			return e
		}
		quiet := []string{}
		for _, id := range ids {
			active, e := guardedTx(tx, []string{id})
			if e != nil {
				return e
			}
			if !active {
				quiet = append(quiet, id)
			}
		}
		removed, e = retirePrunableTx(tx, quiet)
		if e != nil {
			return e
		}
		return deleteDashboardRows(tx, removed)
	})
	if err != nil {
		return nil, err
	}
	return removed, nil
}

func (db *DB) BackfillSessionOwners(name string) (int64, error) {
	if name == "" {
		return 0, errors.New("empty profile")
	}
	result, e := db.SQL.Exec("UPDATE sessions SET profile_name=? WHERE profile_name IS NULL", name)
	if e != nil {
		return 0, e
	}
	return result.RowsAffected()
}

// ReserveDashboardMaintenance takes the same exclusive owner lock as a
// gateway. Callers retain this reservation until the database has closed.
func ReserveDashboardMaintenance(dir string) (*os.File, error) { return lockRecoveryHome(dir) }
