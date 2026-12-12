package store

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func (db *DB) LatestDescendant(ref string) ([]string, error) {
	id, ok, err := db.ResolveID(ref)
	if err != nil || !ok {
		return nil, err
	}
	path := []string{id}
	seen := map[string]bool{id: true}
	for {
		rows, err := db.SQL.Query(`SELECT id,source,coalesce(model_config,'') FROM sessions
			WHERE parent_session_id=? ORDER BY started_at DESC,id DESC`, id)
		if err != nil {
			return nil, err
		}
		next := ""
		for rows.Next() {
			var child, source, cfg string
			if err = rows.Scan(&child, &source, &cfg); err != nil {
				rows.Close()
				return nil, err
			}
			if !seen[child] && !explicitForkChild(source, cfg, id, true) {
				next = child
				break
			}
		}
		if err = rows.Close(); err != nil {
			return nil, err
		}
		if err = rows.Err(); err != nil {
			return nil, err
		}
		if next == "" {
			return path, nil
		}
		id = next
		seen[id] = true
		path = append(path, id)
	}
}

func (db *DB) SessionCounters(id string) (map[string]any, error) {
	var revision, generation int64
	err := db.SQL.QueryRow("SELECT runtime_revision,runtime_generation FROM sessions WHERE id=?", id).Scan(&revision, &generation)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string]any{"session_id": id, "exists": false, "runtime_revision": 0, "runtime_generation": nil}, nil
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"session_id": id, "exists": true, "runtime_revision": revision, "runtime_generation": generation}, nil
}

// An empty transcript has no physical rows. An undo or a compaction can
// leave a zero counter on a conversation which still has recoverable rows.
const emptyDashboardFilter = `ended_at IS NOT NULL AND coalesce(archived,0)=0
AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.session_id=sessions.id)`

func (db *DB) CountEmptySessions() (int, error) {
	var n int
	err := db.SQL.QueryRow("SELECT count(*) FROM sessions WHERE " + emptyDashboardFilter).Scan(&n)
	return n, err
}

// WriteDashboardExport streams all rows, including inactive rows. Keep one
// SQLite cursor for the whole transcript so later pages cannot drift.
func (db *DB) WriteDashboardExport(ctx context.Context, w io.Writer, ref string) (bool, error) {
	id, found, err := db.ResolveID(ref)
	if err != nil || !found {
		return false, err
	}
	row, err := db.exportSessionRow(id, false)
	if err != nil || row == nil {
		return false, err
	}
	rows, err := db.SQL.QueryContext(ctx, "SELECT "+strings.Join(messageWireKeys, ",")+", _compressed_summary FROM messages WHERE session_id=? ORDER BY id", id)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	write := func(text string) error { _, err := io.WriteString(w, text); return err }
	if err = write(strings.TrimSuffix(pyval.JSONDumps(row), "}") + `,"messages":[`); err != nil {
		return true, err
	}
	values := make([]any, len(messageWireKeys))
	ptrs := make([]any, len(values)+1)
	for i := range values {
		ptrs[i] = &values[i]
	}
	var summary any
	ptrs[len(values)] = &summary
	sep := ""
	for rows.Next() {
		if err = rows.Scan(ptrs...); err != nil {
			return true, err
		}
		if err = write(sep + pyval.JSONDumps(wireMessageRow(values, summary))); err != nil {
			return true, err
		}
		sep = ","
	}
	if err = rows.Err(); err != nil {
		return true, err
	}
	return true, write("]}")
}
