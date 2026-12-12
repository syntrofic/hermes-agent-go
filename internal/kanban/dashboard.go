package kanban

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

//go:embed dashboard.json
var dashboardWire []byte

// Dashboard is the column and workflow contract of the bundled dashboard.
// The schema is recorded by testdata/store/record_kanban_dashboard.py. SQL
// projections below use this fixed allowlist even for an imported board.
var Dashboard struct {
	Task, Run, Event, Comment, Attachment, Columns, Severity []string
	Workflow                                                 map[string]any
	Estimate                                                 string
}

func init() {
	if err := json.Unmarshal(dashboardWire, &Dashboard); err != nil {
		panic(err)
	}
}

type DashboardRow = map[string]any

func dashboardRows(db *sql.DB, query string, args ...any) ([]DashboardRow, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	fields, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := []DashboardRow{}
	vals := make([]any, len(fields))
	ptrs := make([]any, len(fields))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		item := DashboardRow{}
		for i, k := range fields {
			v := vals[i]
			if data, ok := v.([]byte); ok {
				v = string(data)
			}
			switch k {
			case "skills", "metadata", "payload":
				var decoded any
				if text, ok := v.(string); ok {
					_ = json.Unmarshal([]byte(text), &decoded)
				}
				v = decoded
				if k == "skills" {
					if entries, ok := decoded.([]any); ok {
						skills := []string{}
						for _, entry := range entries {
							if entry != nil && entry != "" && entry != false && entry != float64(0) {
								skills = append(skills, fmt.Sprint(entry))
							}
						}
						v = skills
					} else {
						v = nil
					}
				}
			case "goal_mode":
				v = v == int64(1) || v == true
			case "created_at", "started_at", "completed_at", "last_heartbeat_at", "claim_expires", "ended_at", "current_run_started_at":
				if s, ok := v.(string); ok {
					v = dashboardEpoch(s)
				}
			}
			item[k] = v
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func dashboardEpoch(raw string) any {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.Unix()
		}
	}
	return nil
}

func DashboardEvents(db *sql.DB, cursor int64) ([]DashboardRow, error) {
	return dashboardRows(db, "SELECT "+strings.Join(Dashboard.Event, ",")+" FROM task_events WHERE id>? ORDER BY id LIMIT 200", cursor)
}

func DashboardRun(db *sql.DB, id int64) (DashboardRow, error) {
	rows, err := dashboardRows(db, "SELECT "+strings.Join(Dashboard.Run, ",")+" FROM task_runs WHERE id=?", id)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

func DashboardAttachments(db *sql.DB, id string) ([]DashboardRow, error) {
	return dashboardRows(db, "SELECT "+strings.Join(Dashboard.Attachment, ",")+" FROM task_attachments WHERE task_id=? ORDER BY created_at,id", id)
}

func DashboardAttachment(db *sql.DB, id int64) (DashboardRow, error) {
	rows, err := dashboardRows(db, "SELECT "+strings.Join(Dashboard.Attachment, ",")+" FROM task_attachments WHERE id=?", id)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

func dashboardTaskQuery() string {
	return "SELECT " + strings.Join(Dashboard.Task, ",") + `,
 (SELECT summary FROM task_runs WHERE task_id=t.id AND summary IS NOT NULL AND summary!='' ORDER BY COALESCE(ended_at,started_at) DESC,id DESC LIMIT 1) AS latest_summary,
 (SELECT started_at FROM task_runs WHERE id=t.current_run_id AND task_id=t.id) AS current_run_started_at`
}

func dashboardAge(t DashboardRow, now int64) {
	age := DashboardRow{"created_age_seconds": nil, "started_age_seconds": nil, "time_to_complete_seconds": nil}
	created, c := t["created_at"].(int64)
	started, s := t["started_at"].(int64)
	if c {
		age["created_age_seconds"] = now - created
	}
	if s {
		age["started_age_seconds"] = now - started
	}
	if end, ok := t["completed_at"].(int64); ok && (c || s) {
		if !s || started == 0 {
			started = created
		}
		age["time_to_complete_seconds"] = end - started
	}
	t["age"] = age
}

func attachDashboardDiagnostics(task DashboardRow, diags []Diagnostic) {
	if len(diags) == 0 {
		return
	}
	kinds := map[string]int{}
	count, idx := 0, -1
	var latest int64
	var highest any
	for _, d := range diags {
		kinds[d.Kind] += d.Count
		count += d.Count
		latest = max(latest, d.LastSeenAt)
		if n := slices.Index(Dashboard.Severity, d.Severity); n > idx {
			idx = n
			highest = d.Severity
		}
	}
	task["diagnostics"] = diags
	task["warnings"] = DashboardRow{"count": count, "kinds": kinds, "latest_at": latest, "highest_severity": highest}
}

func DashboardTask(db *sql.DB, id string, summary bool) (DashboardRow, error) {
	rows, err := dashboardRows(db, dashboardTaskQuery()+" FROM tasks t WHERE t.id=?", id)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	task := rows[0]
	if !summary {
		task["latest_summary"] = nil
	}
	dashboardAge(task, time.Now().Unix())
	return task, nil
}

func DashboardTaskDetail(db *sql.DB, id, stateType, stateName string) (DashboardRow, error) {
	task, err := DashboardTask(db, id, true)
	if err != nil || task == nil {
		return nil, err
	}
	diags, _, err := DiagnosticsOnBoard(db, DiagOpts{TaskID: id})
	if err != nil {
		return nil, err
	}
	attachDashboardDiagnostics(task, diags[id])
	parents, children := TaskRelations(db, id)
	if parents == nil {
		parents = []string{}
	}
	if children == nil {
		children = []string{}
	}
	slices.Sort(parents)
	slices.Sort(children)
	links := []DashboardRow{}
	results := []DashboardRow{}
	seen := map[string]bool{}
	for _, target := range slices.Concat(parents, children) {
		if seen[target] {
			continue
		}
		seen[target] = true
		t, ok := GetTask(db, target)
		if !ok {
			continue
		}
		links = append(links, DashboardRow{"id": t.ID, "title": t.Title, "status": t.Status})
		if slices.Contains(children, target) {
			results = append(results, DashboardRow{"id": t.ID, "title": t.Title, "status": t.Status, "latest_summary": LatestRunSummary(db, target), "result": t.Result})
		}
	}
	comments, err := dashboardRows(db, "SELECT "+strings.Join(Dashboard.Comment, ",")+" FROM task_comments WHERE task_id=? ORDER BY created_at,id", id)
	if err != nil {
		return nil, err
	}
	events, err := dashboardRows(db, "SELECT "+strings.Join(Dashboard.Event, ",")+" FROM task_events WHERE task_id=? ORDER BY id", id)
	if err != nil {
		return nil, err
	}
	files, err := DashboardAttachments(db, id)
	if err != nil {
		return nil, err
	}
	q := "SELECT " + strings.Join(Dashboard.Run, ",") + " FROM task_runs WHERE task_id=?"
	args := []any{id}
	switch stateType {
	case "status", "outcome":
		q += " AND " + stateType + "=?"
		args = append(args, stateName)
	case "":
	default:
		return nil, fmt.Errorf("invalid run state type")
	}
	runs, err := dashboardRows(db, q+" ORDER BY started_at,id", args...)
	if err != nil {
		return nil, err
	}
	return DashboardRow{"task": task, "comments": comments, "events": events, "attachments": files, "links": DashboardRow{"parents": parents, "children": children}, "link_tasks": links, "child_results": results, "runs": runs}, nil
}

func DashboardDiagnostics(db *sql.DB, severity string) (DashboardRow, error) {
	byTask, meta, err := DiagnosticsOnBoard(db, DiagOpts{Severity: severity})
	if err != nil {
		return nil, err
	}
	out := []DashboardRow{}
	count := 0
	for id, d := range byTask {
		task := meta[id]
		count += len(d)
		out = append(out, DashboardRow{"task_id": id, "task_title": task.Title, "task_status": task.Status, "task_assignee": task.Assignee, "diagnostics": d})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i]["diagnostics"].([]Diagnostic)[0], out[j]["diagnostics"].([]Diagnostic)[0]
		if a.Severity != b.Severity {
			return severityIndex(a.Severity) > severityIndex(b.Severity)
		}
		if a.LastSeenAt != b.LastSeenAt {
			return a.LastSeenAt > b.LastSeenAt
		}
		return out[i]["task_id"].(string) < out[j]["task_id"].(string)
	})
	return DashboardRow{"diagnostics": out, "count": count}, nil
}

func DashboardBoard(db *sql.DB, tenant, workflow, step string, archived bool) (DashboardRow, error) {
	q := dashboardTaskQuery() + `,
 (SELECT COUNT(*) FROM task_links WHERE child_id=t.id) AS parents,
 (SELECT COUNT(*) FROM task_links WHERE parent_id=t.id) AS children,
 (SELECT COUNT(*) FROM task_comments WHERE task_id=t.id) AS comment_count,
 (SELECT COUNT(*) FROM task_links l JOIN tasks child ON child.id=l.child_id WHERE l.parent_id=t.id) AS total,
 (SELECT COUNT(*) FROM task_links l JOIN tasks child ON child.id=l.child_id WHERE l.parent_id=t.id AND child.status='done') AS done
 FROM tasks t WHERE 1=1`
	args := []any{}
	for _, f := range [][2]string{{"tenant", tenant}, {"workflow_template_id", workflow}, {"current_step_key", step}} {
		if f[1] != "" {
			q += " AND " + f[0] + "=?"
			args = append(args, f[1])
		}
	}
	names := slices.Clone(Dashboard.Columns)
	if archived {
		names = append(names, "archived")
	} else {
		q += " AND status!='archived'"
	}
	rows, err := dashboardRows(db, q+" ORDER BY priority DESC,created_at ASC", args...)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	diags, _, err := DiagnosticsOnBoard(db, DiagOpts{Now: now})
	if err != nil {
		return nil, err
	}
	buckets := map[string][]DashboardRow{}
	for _, name := range names {
		buckets[name] = []DashboardRow{}
	}
	for _, t := range rows {
		dashboardAge(t, now)
		if text, ok := t["latest_summary"].(string); ok {
			r := []rune(text)
			t["latest_summary"] = string(r[:min(200, len(r))])
		}
		t["progress"] = nil
		if t["total"] != int64(0) {
			t["progress"] = DashboardRow{"done": t["done"], "total": t["total"]}
		}
		t["link_counts"] = DashboardRow{"parents": t["parents"], "children": t["children"]}
		for _, field := range []string{"parents", "children", "total", "done"} {
			delete(t, field)
		}
		attachDashboardDiagnostics(t, diags[t["id"].(string)])
		name, _ := t["status"].(string)
		if _, ok := buckets[name]; !ok {
			name = "todo"
		}
		buckets[name] = append(buckets[name], t)
	}
	done := buckets["done"]
	sort.Slice(done, func(i, j int) bool {
		a, aok := done[i]["completed_at"].(int64)
		b, bok := done[j]["completed_at"].(int64)
		if aok != bok {
			return aok
		}
		if a != b {
			return a > b
		}
		return done[i]["id"].(string) > done[j]["id"].(string)
	})
	columns := []DashboardRow{}
	for _, name := range names {
		columns = append(columns, DashboardRow{"name": name, "tasks": buckets[name]})
	}
	tenantRows, err := dashboardRows(db, "SELECT DISTINCT tenant FROM tasks WHERE tenant IS NOT NULL ORDER BY tenant")
	if err != nil {
		return nil, err
	}
	tenants := []any{}
	for _, row := range tenantRows {
		tenants = append(tenants, row["tenant"])
	}
	entries, err := KnownAssignees(db)
	if err != nil {
		return nil, err
	}
	assignees := []string{}
	for _, a := range entries {
		assignees = append(assignees, a.Name)
	}
	cursor, err := MaxEventID(db)
	if err != nil {
		return nil, err
	}
	return DashboardRow{"columns": columns, "tenants": tenants, "assignees": assignees, "latest_event_id": cursor, "now": now}, nil
}
