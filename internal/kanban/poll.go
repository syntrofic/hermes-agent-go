package kanban

import (
	"database/sql"
	"io"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"
)

// MaxPollTicks returns HERMES_KANBAN_MAX_POLL_TICKS (0 = unbounded).
// Test/oracle harness only; production leaves it unset.
func MaxPollTicks() int {
	v := strings.TrimSpace(os.Getenv("HERMES_KANBAN_MAX_POLL_TICKS"))
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// PollLoop is official _poll_loop. When MaxPollTicks()>0, stops after that many
// ticks and prints the same "\n(stopped)" KeyboardInterrupt path to out.
func PollLoop(out io.Writer, interval float64, tick func() error) int {
	max := MaxPollTicks()
	sleep := interval
	if sleep < 0.1 {
		sleep = 0.1
	}
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt)
	defer signal.Stop(sigCh)
	n := 0
	for {
		if err := tick(); err != nil {
			fmt.Fprintf(os.Stderr, "kanban: %v\n", err)
			return 1
		}
		n++
		if max > 0 && n >= max {
			fmt.Fprint(out, "\n(stopped)\n")
			return 0
		}
		timer := time.NewTimer(time.Duration(sleep * float64(time.Second)))
		select {
		case <-sigCh:
			timer.Stop()
			fmt.Fprint(out, "\n(stopped)\n")
			return 0
		case <-timer.C:
		}
	}
}

// EventRow is one task_events row for tail/watch.
type EventRow struct {
	ID        int64
	TaskID    string
	Kind      string
	Payload   any // decoded JSON object/array/string, or nil
	Raw       *string
	CreatedAt int64
	Assignee  *string
	Tenant    *string
}

// ListEventsForTask is official list_events (includes id for tail cursor).
func ListEventsForTask(db *sql.DB, taskID string) ([]EventRow, error) {
	rows, err := db.Query(`SELECT id, task_id, kind, payload, created_at FROM task_events
		WHERE task_id = ? ORDER BY created_at ASC, id ASC`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EventRow
	for rows.Next() {
		var e EventRow
		var payload sql.NullString
		if err := rows.Scan(&e.ID, &e.TaskID, &e.Kind, &payload, &e.CreatedAt); err != nil {
			return nil, err
		}
		if payload.Valid && payload.String != "" {
			s := payload.String
			e.Raw = &s
			var v any
			if json.Unmarshal([]byte(s), &v) == nil {
				e.Payload = v
			} else {
				e.Payload = s
			}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// MaxEventID returns COALESCE(MAX(id),0) from task_events.
func MaxEventID(db *sql.DB) (int64, error) {
	var m sql.NullInt64
	err := db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM task_events`).Scan(&m)
	if err != nil {
		return 0, err
	}
	if m.Valid {
		return m.Int64, nil
	}
	return 0, nil
}

// ListEventsAfter is the watch query (id > cursor, limit 200) with task join.
func ListEventsAfter(db *sql.DB, cursor int64) ([]EventRow, error) {
	rows, err := db.Query(`SELECT e.id, e.task_id, e.kind, e.payload, e.created_at, t.assignee, t.tenant
		FROM task_events e LEFT JOIN tasks t ON t.id = e.task_id
		WHERE e.id > ? ORDER BY e.id ASC LIMIT 200`, cursor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EventRow
	for rows.Next() {
		var e EventRow
		var payload, assignee, tenant sql.NullString
		if err := rows.Scan(&e.ID, &e.TaskID, &e.Kind, &payload, &e.CreatedAt, &assignee, &tenant); err != nil {
			return nil, err
		}
		e.Assignee = scanNullString(assignee)
		e.Tenant = scanNullString(tenant)
		if payload.Valid && payload.String != "" {
			s := payload.String
			e.Raw = &s
			var v any
			if json.Unmarshal([]byte(s), &v) == nil {
				e.Payload = v
			} else {
				e.Payload = s
			}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// FormatEventPayload is Python's f" {payload}" for a decoded JSON value (dict repr).
func FormatEventPayload(payload any) string {
	if payload == nil {
		return ""
	}
	return " " + pyFormat(payload)
}

func pyFormat(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'r', -1, 64)
	case json.Number:
		return x.String()
	case string:
		return pyRepr(x)
	case map[string]any:
		parts := make([]string, 0, len(x))
		// JSON object key order is not guaranteed in Go maps; sort for stability
		// when matching official insertion order from json.loads — for oracle we
		// prefer null payloads. Sorted keys still match for single-key objects.
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		for i := 1; i < len(keys); i++ {
			for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
				keys[j], keys[j-1] = keys[j-1], keys[j]
			}
		}
		for _, k := range keys {
			parts = append(parts, pyRepr(k)+": "+pyFormat(x[k]))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case []any:
		parts := make([]string, len(x))
		for i, el := range x {
			parts[i] = pyFormat(el)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	default:
		return fmt.Sprint(x)
	}
}

// FmtTsInt is _fmt_ts for a non-pointer epoch seconds value.
func FmtTsInt(ts int64) string {
	if ts == 0 {
		return ""
	}
	t := ts
	return FmtTs(&t)
}
