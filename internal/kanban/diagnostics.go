package kanban

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	_ "modernc.org/sqlite"
)

// ListDiagnostics runs the official board diagnostics scan read-only.
// Missing DB → empty (fleet) or not-found handled by caller for --task.
// Never creates schema / pointer / board.json; never init_db / recompute_ready.
func ListDiagnostics(opts DiagOpts) (map[string][]Diagnostic, map[string]DiagTask, error) {
	db, ok := openCurrentBoardRO()
	if !ok {
		if strings.TrimSpace(opts.TaskID) != "" {
			return nil, nil, errNoSuchTask(opts.TaskID)
		}
		return map[string][]Diagnostic{}, map[string]DiagTask{}, nil
	}
	defer db.Close()
	return DiagnosticsOnBoard(db, opts)
}

// DiagnosticsOnBoard keeps a dashboard request bound to its selected board.
func DiagnosticsOnBoard(db *sql.DB, opts DiagOpts) (map[string][]Diagnostic, map[string]DiagTask, error) {
	now := opts.Now
	if now == 0 {
		now = time.Now().Unix()
	}
	cfg := RuntimeDiagConfig()
	for k, v := range opts.Config {
		cfg[k] = v
	}

	out := map[string][]Diagnostic{}
	meta := map[string]DiagTask{}

	if tid := strings.TrimSpace(opts.TaskID); tid != "" {
		t, ok := getDiagTask(db, tid)
		if !ok {
			return nil, nil, errNoSuchTask(tid)
		}
		ev := listEvents(db, tid)
		runs := listRuns(db, tid, "", "")
		g := graphContext(db, tid)
		dl := ComputeTaskDiagnostics(t, ev, runs, now, cfg, &g)
		out[tid] = dl
		meta[tid] = t
	} else {
		tasks := listNonArchivedDiagTasks(db)
		ids := make([]string, 0, len(tasks))
		for _, t := range tasks {
			ids = append(ids, t.ID)
		}
		graphs := graphContexts(db, ids)
		for _, t := range tasks {
			ev := listEvents(db, t.ID)
			runs := listRuns(db, t.ID, "", "")
			g := graphs[t.ID]
			dl := ComputeTaskDiagnostics(t, ev, runs, now, cfg, &g)
			if len(dl) == 0 {
				continue
			}
			out[t.ID] = dl
			meta[t.ID] = t
		}
	}

	if sev := strings.TrimSpace(opts.Severity); sev != "" {
		floor := severityIndex(sev)
		if floor < 0 {
			return nil, nil, fmt.Errorf("invalid severity")
		}
		filtered := map[string][]Diagnostic{}
		for tid, dl := range out {
			var kept []Diagnostic
			for _, d := range dl {
				if severityIndex(d.Severity) >= floor {
					kept = append(kept, d)
				}
			}
			if len(kept) > 0 {
				filtered[tid] = kept
			}
		}
		// One-task mode always keeps the key even if filtered empty.
		if tid := strings.TrimSpace(opts.TaskID); tid != "" {
			if _, ok := filtered[tid]; !ok {
				filtered[tid] = []Diagnostic{}
			}
		}
		out = filtered
	}
	return out, meta, nil
}

type errNoSuchTask string

func (e errNoSuchTask) Error() string { return "no such task: " + string(e) }

func severityIndex(s string) int {
	for i, v := range SeverityOrder {
		if v == s {
			return i
		}
	}
	return -1
}

func listNonArchivedDiagTasks(db *sql.DB) []DiagTask {
	rows, err := db.Query(`SELECT id, title, body, assignee, status, priority, tenant, workspace_kind, workspace_path, branch_name, project_id, created_by, created_at, started_at, completed_at, result, skills, max_runtime_seconds, max_retries, model_override, provider_override, session_id, workflow_template_id, current_step_key, completion_contract, last_failure_error,
COALESCE(consecutive_failures, 0), claim_lock, claim_expires, last_heartbeat_at, worker_pid, worker_started_at, current_run_id
FROM tasks WHERE status != 'archived'`)
	if err != nil {
		// Fallback without optional columns (legacy fixture schemas).
		rows, err = db.Query(`SELECT id, title, body, assignee, status, priority, tenant, workspace_kind, workspace_path, branch_name, project_id, created_by, created_at, started_at, completed_at, result, skills, max_runtime_seconds, max_retries, model_override, provider_override, session_id, workflow_template_id, current_step_key, completion_contract, last_failure_error
FROM tasks WHERE status != 'archived'`)
		if err != nil {
			return nil
		}
		defer rows.Close()
		var out []DiagTask
		for rows.Next() {
			t, err := scanTask(rows)
			if err != nil {
				continue
			}
			out = append(out, DiagTask{Task: t})
		}
		return out
	}
	defer rows.Close()
	var out []DiagTask
	for rows.Next() {
		dt, err := scanDiagTask(rows)
		if err != nil {
			continue
		}
		out = append(out, dt)
	}
	return out
}

func getDiagTask(db *sql.DB, id string) (DiagTask, bool) {
	row := db.QueryRow(`SELECT id, title, body, assignee, status, priority, tenant, workspace_kind, workspace_path, branch_name, project_id, created_by, created_at, started_at, completed_at, result, skills, max_runtime_seconds, max_retries, model_override, provider_override, session_id, workflow_template_id, current_step_key, completion_contract, last_failure_error,
COALESCE(consecutive_failures, 0), claim_lock, claim_expires, last_heartbeat_at, worker_pid, worker_started_at, current_run_id
FROM tasks WHERE id = ?`, id)
	dt, err := scanDiagTask(row)
	if err == nil {
		return dt, true
	}
	t, ok := getTask(db, id)
	if !ok {
		return DiagTask{}, false
	}
	return DiagTask{Task: t}, true
}

func scanDiagTask(row rowScanner) (DiagTask, error) {
	var dt DiagTask
	var body, assignee, tenant, wsp, branch, project, createdBy, result, skills, model, provider, session, wtid, step, contract, lastFail sql.NullString
	var createdAt, startedAt, completedAt sql.NullInt64
	var maxRuntime, maxRetries sql.NullInt64
	var consec int
	var claimLock sql.NullString
	var claimExp, lastHB, workerPID, curRun sql.NullInt64
	var workerStarted any
	err := row.Scan(
		&dt.ID, &dt.Title, &body, &assignee, &dt.Status, &dt.Priority, &tenant,
		&dt.WorkspaceKind, &wsp, &branch, &project, &createdBy,
		&createdAt, &startedAt, &completedAt, &result, &skills,
		&maxRuntime, &maxRetries, &model, &provider, &session, &wtid, &step, &contract, &lastFail,
		&consec, &claimLock, &claimExp, &lastHB, &workerPID, &workerStarted, &curRun,
	)
	if err != nil {
		return dt, err
	}
	dt.Body = nullStr(body)
	dt.Assignee = nullStr(assignee)
	dt.Tenant = nullStr(tenant)
	dt.WorkspacePath = nullStr(wsp)
	dt.BranchName = nullStr(branch)
	dt.ProjectID = nullStr(project)
	dt.CreatedBy = nullStr(createdBy)
	dt.CreatedAt = nullInt(createdAt)
	dt.StartedAt = nullInt(startedAt)
	dt.CompletedAt = nullInt(completedAt)
	dt.Result = nullStr(result)
	dt.Skills = parseSkills(skills.String)
	if dt.Skills == nil {
		dt.Skills = []string{}
	}
	dt.MaxRuntimeSeconds = nullIntToInt(maxRuntime)
	dt.MaxRetries = nullIntToInt(maxRetries)
	dt.ModelOverride = emptyNull(model)
	dt.ProviderOverride = emptyNull(provider)
	dt.SessionID = nullStr(session)
	dt.WorkflowTemplateID = nullStr(wtid)
	dt.CurrentStepKey = nullStr(step)
	dt.CompletionContract = nullStr(contract)
	dt.LastFailureError = nullStr(lastFail)
	dt.ConsecutiveFailures = consec
	dt.ClaimLock = nullStr(claimLock)
	dt.ClaimExpires = nullInt(claimExp)
	dt.LastHeartbeatAt = nullInt(lastHB)
	dt.WorkerPID = nullInt(workerPID)
	dt.WorkerStartedAt = workerStarted
	dt.CurrentRunID = nullInt(curRun)
	return dt, nil
}

func graphContext(db *sql.DB, taskID string) TaskGraph {
	m := graphContexts(db, []string{taskID})
	return m[taskID]
}

func graphContexts(db *sql.DB, ids []string) map[string]TaskGraph {
	out := map[string]TaskGraph{}
	for _, id := range ids {
		out[id] = TaskGraph{Parents: []GraphNode{}, Children: []GraphNode{}}
	}
	if len(ids) == 0 {
		return out
	}
	placeholders := strings.TrimRight(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	load := func(bucket, own, other string) {
		q := fmt.Sprintf(`SELECT l.%s AS owner_id, t.id, t.title, t.status FROM task_links l JOIN tasks t ON t.id = l.%s WHERE l.%s IN (%s) ORDER BY l.%s, t.id`, own, other, own, placeholders, own)
		rows, err := db.Query(q, args...)
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var owner, id, title, status string
			if rows.Scan(&owner, &id, &title, &status) != nil {
				continue
			}
			g := out[owner]
			n := GraphNode{ID: id, Title: title, Status: status}
			if bucket == "parents" {
				g.Parents = append(g.Parents, n)
			} else {
				g.Children = append(g.Children, n)
			}
			out[owner] = g
		}
	}
	load("parents", "child_id", "parent_id")
	load("children", "parent_id", "child_id")
	return out
}

// DispatchProfilesAllowlistSummary is official dispatch_profile_allowlist_summary
// for fixture homes: key absent → "any"; present empty → fail-closed message;
// present names → sorted join (normalize: lower / default). Does not probe real
// profile directories outside the fixture HERMES_HOME.
func DispatchProfilesAllowlistSummary() string {
	cfg, err := config.LoadUser(home.ConfigPath())
	if err != nil {
		return "none (fail-closed: kanban.dispatch_profiles is present but names no valid profile, or the config could not be read — omit the key to allow any)"
	}
	if cfg == nil {
		return "any"
	}
	rawKanban, ok := cfg.Get("kanban")
	if !ok || rawKanban == nil {
		return "any"
	}
	km, ok := rawKanban.(*pyval.Map)
	if !ok {
		return "none (fail-closed: kanban.dispatch_profiles is present but names no valid profile, or the config could not be read — omit the key to allow any)"
	}
	if _, ok := km.Get("dispatch_profiles"); !ok {
		return "any"
	}
	raw, _ := km.Get("dispatch_profiles")
	if raw == nil {
		return "none (fail-closed: kanban.dispatch_profiles is present but names no valid profile, or the config could not be read — omit the key to allow any)"
	}
	var names []string
	switch v := raw.(type) {
	case string:
		if strings.TrimSpace(v) == "" {
			return "none (fail-closed: kanban.dispatch_profiles is present but names no valid profile, or the config could not be read — omit the key to allow any)"
		}
		for _, p := range strings.Split(v, ",") {
			if n, err := normalizeProfileName(p); err == nil {
				names = append(names, n)
			}
		}
	case []any:
		for _, e := range v {
			s, ok := e.(string)
			if !ok {
				continue
			}
			if n, err := normalizeProfileName(s); err == nil {
				names = append(names, n)
			}
		}
	default:
		return "none (fail-closed: kanban.dispatch_profiles is present but names no valid profile, or the config could not be read — omit the key to allow any)"
	}
	if len(names) == 0 {
		return "none (fail-closed: kanban.dispatch_profiles is present but names no valid profile, or the config could not be read — omit the key to allow any)"
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func normalizeProfileName(name string) (string, error) {
	s := strings.TrimSpace(name)
	if s == "" {
		return "", fmt.Errorf("empty")
	}
	if strings.EqualFold(s, "default") {
		return "default", nil
	}
	return strings.ToLower(s), nil
}

// FormatDiagnosticsText is official non-JSON diagnostics typography.
func FormatDiagnosticsText(diags map[string][]Diagnostic, meta map[string]DiagTask, allowlist string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "kanban.dispatch_profiles: %s\n", allowlist)
	if len(diags) == 0 {
		b.WriteString("No active diagnostics on this board.\n")
		return b.String()
	}
	total := 0
	ids := make([]string, 0, len(diags))
	for tid, dl := range diags {
		total += len(dl)
		ids = append(ids, tid)
	}
	sort.Strings(ids)
	fmt.Fprintf(&b, "%d active diagnostic(s) across %d task(s):\n\n", total, len(diags))
	for _, tid := range ids {
		dl := diags[tid]
		m := meta[tid]
		assignee := "(unassigned)"
		if m.Assignee != nil && *m.Assignee != "" {
			assignee = *m.Assignee
		}
		status := m.Status
		if status == "" {
			status = "?"
		}
		title := m.Title
		if title == "" {
			title = "(untitled)"
		}
		fmt.Fprintf(&b, "  %s  %-8s  @%-18s  %s\n", tid, status, assignee, title)
		printDiagnostics(&b, dl, "    ", true)
		b.WriteByte('\n')
	}
	return b.String()
}

func printDiagnostics(b *strings.Builder, diags []Diagnostic, indent string, withKind bool) {
	sevMarker := map[string]string{"warning": "⚠", "error": "!!", "critical": "!!!"}
	for _, d := range diags {
		head := d.Title
		if withKind {
			head = d.Kind + ": " + d.Title
		}
		marker := sevMarker[d.Severity]
		if marker == "" {
			marker = "?"
		}
		fmt.Fprintf(b, "%s%s [%s] %s\n", indent, marker, d.Severity, head)
		if len(d.Data) > 0 {
			var bits []string
			keys := make([]string, 0, len(d.Data))
			for k := range d.Data {
				keys = append(keys, k)
			}
			sort.Strings(keys) // stable for tests; official uses insertion order
			for _, k := range keys {
				v := d.Data[k]
				if list, ok := v.([]string); ok {
					bits = append(bits, fmt.Sprintf("%s=%s", k, strings.Join(list, ",")))
				} else if list, ok := v.([]any); ok {
					parts := make([]string, 0, len(list))
					for _, x := range list {
						parts = append(parts, fmt.Sprint(x))
					}
					bits = append(bits, fmt.Sprintf("%s=%s", k, strings.Join(parts, ",")))
				} else {
					bits = append(bits, fmt.Sprintf("%s=%v", k, v))
				}
			}
			if len(bits) > 0 {
				fmt.Fprintf(b, "%s   data: %s\n", indent, strings.Join(bits, " | "))
			}
		}
		for _, a := range d.Actions {
			if a.Suggested {
				fmt.Fprintf(b, "%s   → %s\n", indent, a.Label)
			}
		}
	}
}

// FormatDiagnosticsJSON is official --json diagnostics body (per-task rows + trailing allowlist row).
func FormatDiagnosticsJSON(diags map[string][]Diagnostic, meta map[string]DiagTask, allowlist string) string {
	ids := make([]string, 0, len(diags))
	for tid := range diags {
		ids = append(ids, tid)
	}
	sort.Strings(ids)
	rows := make([]map[string]any, 0, len(ids)+1)
	for _, tid := range ids {
		m := meta[tid]
		row := map[string]any{
			"task_id":     tid,
			"title":       m.Title,
			"status":      m.Status,
			"assignee":    m.Assignee,
			"diagnostics": diags[tid],
		}
		rows = append(rows, row)
	}
	rows = append(rows, map[string]any{
		"task_id":           nil,
		"dispatch_profiles": allowlist,
		"diagnostics":       []Diagnostic{},
	})
	b, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return "[]\n"
	}
	return string(b) + "\n"
}
