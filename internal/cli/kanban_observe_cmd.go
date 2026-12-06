package cli

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func init() {
	Register("kanban stats", cmdKanbanStats)
	Register("kanban runs", cmdKanbanRuns)
	Register("kanban log", cmdKanbanLog)
	Register("kanban context", cmdKanbanContext)
	Register("kanban gc", cmdKanbanGC)
	Register("kanban repair", cmdKanbanRepair)
}

func cmdKanbanStats(c *Ctx) int {
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	stats, err := kanban.ComputeBoardStats(db)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	if boolArg(c, "json") {
		// Preserve official key order.
		type out struct {
			ByStatus              map[string]int            `json:"by_status"`
			ByAssignee            map[string]map[string]int `json:"by_assignee"`
			OldestReadyAgeSeconds *int64                    `json:"oldest_ready_age_seconds"`
			Now                   int64                     `json:"now"`
		}
		enc := json.NewEncoder(c.Stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		_ = enc.Encode(out{
			ByStatus: stats.ByStatus, ByAssignee: stats.ByAssignee,
			OldestReadyAgeSeconds: stats.OldestReadyAgeSeconds, Now: stats.Now,
		})
		return 0
	}
	fmt.Fprintln(c.Stdout, "By status:")
	for _, k := range kanban.DefaultWorkflowKeys {
		fmt.Fprintf(c.Stdout, "  %-8s  %d\n", k, stats.ByStatus[k])
	}
	if len(stats.ByAssignee) > 0 {
		fmt.Fprintln(c.Stdout, "\nBy assignee:")
		names := make([]string, 0, len(stats.ByAssignee))
		for who := range stats.ByAssignee {
			names = append(names, who)
		}
		sort.Strings(names)
		for _, who := range names {
			fmt.Fprintf(c.Stdout, "  %-20s  %s\n", who, kanban.FmtCounts(stats.ByAssignee[who], ""))
		}
	}
	if stats.OldestReadyAgeSeconds != nil {
		fmt.Fprintf(c.Stdout, "\nOldest ready task age: %ds\n", *stats.OldestReadyAgeSeconds)
	}
	return 0
}

func cmdKanbanRuns(c *Ctx) int {
	st := optStr(c, "state_type")
	sn := optStr(c, "state_name")
	if (st == nil) != (sn == nil) {
		fmt.Fprintln(c.Stderr, "kanban runs: pass both --state-type and --state-name, or omit both")
		return 2
	}
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	runs, err := kanban.ListRuns(db, strArg(c, "task_id"), true, st, sn)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	if boolArg(c, "json") {
		type row struct {
			ID        int64   `json:"id"`
			Profile   *string `json:"profile"`
			Status    string  `json:"status"`
			Outcome   *string `json:"outcome"`
			StartedAt int64   `json:"started_at"`
			EndedAt   *int64  `json:"ended_at"`
			Summary   *string `json:"summary"`
			Error     *string `json:"error"`
			Metadata  *string `json:"metadata"`
			WorkerPID *int64  `json:"worker_pid"`
			StepKey   *string `json:"step_key"`
		}
		out := make([]row, 0, len(runs))
		for _, r := range runs {
			out = append(out, row{
				ID: r.ID, Profile: r.Profile, Status: r.Status, Outcome: r.Outcome,
				StartedAt: r.StartedAt, EndedAt: r.EndedAt, Summary: r.Summary, Error: r.Error,
				Metadata: r.Metadata, WorkerPID: r.WorkerPID, StepKey: r.StepKey,
			})
		}
		enc := json.NewEncoder(c.Stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		_ = enc.Encode(out)
		return 0
	}
	if len(runs) == 0 {
		fmt.Fprintf(c.Stdout, "(no runs yet for %s)\n", strArg(c, "task_id"))
		return 0
	}
	fmt.Fprintf(c.Stdout, "%-3s  %-12s  %-16s  %8s  %s\n", "#", "OUTCOME", "PROFILE", "ELAPSED", "STARTED")
	now := time.Now().Unix()
	for i, r := range runs {
		end := now
		if r.EndedAt != nil {
			end = *r.EndedAt
		}
		elapsed := end - r.StartedAt
		if elapsed < 0 {
			elapsed = 0
		}
		el := kanban.FormatElapsed(elapsed)
		outcome := "(running)"
		if r.EndedAt != nil {
			if r.Outcome != nil && *r.Outcome != "" {
				outcome = *r.Outcome
			} else {
				outcome = r.Status
			}
		} else if r.Outcome != nil && *r.Outcome != "" {
			outcome = *r.Outcome
		}
		prof := "-"
		if r.Profile != nil && *r.Profile != "" {
			prof = *r.Profile
		}
		started := kanban.FmtTs(&r.StartedAt)
		fmt.Fprintf(c.Stdout, "%3d  %-12s  %-16s  %8s  %s\n", i+1, outcome, prof, el, started)
		if r.Summary != nil && *r.Summary != "" {
			line := strings.Split(*r.Summary, "\n")[0]
			if len(line) > 100 {
				line = line[:100]
			}
			fmt.Fprintf(c.Stdout, "     → %s\n", line)
		}
		if r.Error != nil && *r.Error != "" {
			errLine := *r.Error
			if len(errLine) > 100 {
				errLine = errLine[:100]
			}
			fmt.Fprintf(c.Stdout, "     ✖ %s\n", errLine)
		}
	}
	return 0
}

func cmdKanbanLog(c *Ctx) int {
	var tail *int
	if v, ok := c.Args["tail"]; ok && v != nil {
		n := intArg(c, "tail", 0)
		tail = &n
	}
	content, err := kanban.ReadWorkerLog(strArg(c, "task_id"), tail)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	if content == nil {
		fmt.Fprintf(c.Stderr, "(no log for %s — task may not have spawned yet)\n", strArg(c, "task_id"))
		return 1
	}
	fmt.Fprint(c.Stdout, *content)
	if !strings.HasSuffix(*content, "\n") {
		fmt.Fprint(c.Stdout, "\n")
	}
	return 0
}

func cmdKanbanContext(c *Ctx) int {
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	text, err := kanban.BuildWorkerContext(db, strArg(c, "task_id"))
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	fmt.Fprint(c.Stdout, text)
	fmt.Fprint(c.Stdout, "\n")
	return 0
}

func cmdKanbanGC(c *Ctx) int {
	eventDays := intArg(c, "event_retention_days", 30)
	logDays := intArg(c, "log_retention_days", 30)
	if eventDays < 0 || logDays < 0 {
		fmt.Fprintln(c.Stderr, "kanban gc: retention days must be >= 0 (0 disables that sweep)")
		return 2
	}
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	removedWS, err := kanban.GCWorkspacesArchivedScratch(db)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	removedEvents := 0
	if eventDays > 0 {
		removedEvents, err = kanban.GCEvents(db, eventDays*24*3600)
		if err != nil {
			fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
			return 1
		}
	}
	removedLogs := 0
	if logDays > 0 {
		removedLogs, err = kanban.GCWorkerLogs(logDays * 24 * 3600)
		if err != nil {
			fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
			return 1
		}
	}
	fmt.Fprintf(c.Stdout, "GC complete: %d workspace(s), %d event row(s), %d log file(s) removed\n",
		removedWS, removedEvents, removedLogs)
	return 0
}

func cmdKanbanRepair(c *Ctx) int {
	report, err := kanban.RepairDB("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban repair: %v\n", err)
		return 1
	}
	if boolArg(c, "json") {
		type out struct {
			Status             string   `json:"status"`
			DBPath             string   `json:"db_path"`
			Messages           []string `json:"messages"`
			PostRepairMessages []string `json:"post_repair_messages"`
			BackupPath         *string  `json:"backup_path"`
			Reindexed          []string `json:"reindexed"`
		}
		msgs := report.Messages
		if msgs == nil {
			msgs = []string{}
		}
		post := report.PostRepairMessages
		if post == nil {
			post = []string{}
		}
		re := report.Reindexed
		if re == nil {
			re = []string{}
		}
		enc := json.NewEncoder(c.Stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		_ = enc.Encode(out{
			Status: report.Status, DBPath: report.DBPath, Messages: msgs,
			PostRepairMessages: post, BackupPath: report.BackupPath, Reindexed: re,
		})
		if report.Status == "ok" || report.Status == "repaired" || report.Status == "missing" {
			return 0
		}
		return 1
	}
	switch report.Status {
	case "missing":
		fmt.Fprintf(c.Stdout, "No kanban DB at %s — nothing to repair.\n", report.DBPath)
		return 0
	case "ok":
		fmt.Fprintf(c.Stdout, "%s: integrity_check ok — no repair needed.\n", report.DBPath)
		return 0
	case "repaired":
		fmt.Fprintf(c.Stdout, "%s: repaired.\n", report.DBPath)
		fmt.Fprintf(c.Stdout, "  reindexed: %s\n", strings.Join(report.Reindexed, ", "))
		if report.BackupPath != nil {
			fmt.Fprintf(c.Stdout, "  pre-repair backup: %s\n", *report.BackupPath)
		}
		fmt.Fprintln(c.Stdout, "  integrity_check now ok.")
		return 0
	default:
		fmt.Fprintf(c.Stderr, "%s: CORRUPT.\n", report.DBPath)
		for i, line := range report.Messages {
			if i >= 10 {
				break
			}
			fmt.Fprintf(c.Stderr, "  %s\n", line)
		}
		return 1
	}
}

