package kanban

import (
	"database/sql"
	"encoding/json"
	"strings"
)

type execQuerier interface {
	Exec(query string, args ...any) (sql.Result, error)
	QueryRow(query string, args ...any) *sql.Row
	Query(query string, args ...any) (*sql.Rows, error)
}

// AppendEvent is official _append_event.
func AppendEvent(db execQuerier, taskID, kind string, payload any, runID *int64) error {
	var raw any
	if payload != nil {
		switch p := payload.(type) {
		case string:
			if p != "" {
				raw = p
			}
		default:
			b, err := jsonMarshalNoHTML(payload)
			if err != nil {
				return err
			}
			// Official _json_or_null: falsy obj → NULL. Empty map/slice are falsy in Python.
			if len(b) == 0 || string(b) == "null" || string(b) == "{}" || string(b) == "[]" {
				raw = nil
			} else {
				raw = string(b)
			}
		}
	}
	var rid any
	if runID != nil {
		rid = *runID
	}
	_, err := db.Exec(
		`INSERT INTO task_events (task_id, run_id, kind, payload, created_at) VALUES (?, ?, ?, ?, ?)`,
		taskID, rid, kind, raw, nowUnix(),
	)
	return err
}

func jsonMarshalNoHTML(v any) ([]byte, error) {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return []byte(strings.TrimSuffix(buf.String(), "\n")), nil
}

func taskStatus(db execQuerier, taskID string) (string, bool) {
	var st string
	err := db.QueryRow(`SELECT status FROM tasks WHERE id = ?`, taskID).Scan(&st)
	if err != nil {
		return "", false
	}
	return st, true
}

func requireTask(db execQuerier, taskID string) error {
	var one int
	err := db.QueryRow(`SELECT 1 FROM tasks WHERE id = ?`, taskID).Scan(&one)
	if err != nil {
		return errf("unknown task %s", taskID)
	}
	return nil
}
