package kanban

import (
	"database/sql"
)

// AssigneeEntry is one known_assignees row.
type AssigneeEntry struct {
	Name   string         `json:"name"`
	OnDisk bool           `json:"on_disk"`
	Counts map[string]int `json:"counts"`
}

// CountsByAssignee is official _counts_by_assignee.
func CountsByAssignee(db *sql.DB) (map[string]map[string]int, error) {
	rows, err := db.Query(`SELECT assignee, status, COUNT(*) AS n FROM tasks
		WHERE status != 'archived' AND assignee IS NOT NULL
		GROUP BY assignee, status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]int{}
	for rows.Next() {
		var who, status string
		var n int
		if err := rows.Scan(&who, &status, &n); err != nil {
			return nil, err
		}
		if out[who] == nil {
			out[who] = map[string]int{}
		}
		out[who][status] = n
	}
	return out, rows.Err()
}

// KnownAssignees is official known_assignees.
func KnownAssignees(db *sql.DB) ([]AssigneeEntry, error) {
	onDisk := map[string]bool{}
	for _, n := range ListProfilesOnDisk() {
		onDisk[n] = true
	}
	counts, err := CountsByAssignee(db)
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for n := range onDisk {
		names[n] = true
	}
	for n := range counts {
		names[n] = true
	}
	list := make([]string, 0, len(names))
	for n := range names {
		list = append(list, n)
	}
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j] < list[j-1]; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
	out := make([]AssigneeEntry, 0, len(list))
	for _, n := range list {
		c := counts[n]
		if c == nil {
			c = map[string]int{}
		}
		out = append(out, AssigneeEntry{Name: n, OnDisk: onDisk[n], Counts: c})
	}
	return out, nil
}
