package server

import (
	"cmp"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/cron"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

type cronRunAttempt struct {
	id, status, reason string
	claimed, finished  float64
}

func (a cronRunAttempt) title(fallback string) string {
	label := strings.ToUpper(strings.ReplaceAll(a.status, "_", " "))
	if label == "" || label == "UNKNOWN" {
		return fallback
	}
	if a.reason != "" && slices.Contains([]string{"CANCELLED", "FAILED", "MISSED"}, label) {
		return label + " · " + a.reason
	}
	return label + " · " + fallback
}

func cronTimestamp(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int64:
		return float64(x)
	case string:
		if t, e := time.Parse(time.RFC3339Nano, x); e == nil {
			return float64(t.UnixMicro()) / 1e6
		}
		if t, e := time.ParseInLocation("2006-01-02T15:04:05", x, time.Local); e == nil {
			return float64(t.UnixMicro()) / 1e6
		}
	}
	return 0
}
func cronDoc(id string, when float64, title, preview string) map[string]any {
	row := map[string]any{"id": id, "source": "cron_output", "started_at": when, "last_active": when, "ended_at": when, "input_tokens": 0, "output_tokens": 0, "message_count": 0, "tool_call_count": 0, "title": title, "model": nil, "cwd": nil, "preview": nil, "archived": false, "is_active": false}
	if preview != "" {
		row["preview"] = preview
	}
	return row
}

func cronPreview(dir *os.Root, name string) string {
	f, e := dir.Open(name)
	if e != nil {
		return ""
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() {
		return ""
	}
	data, _ := io.ReadAll(io.LimitReader(f, 1<<20))
	text := strings.TrimPrefix(strings.ToValidUTF8(string(data), "�"), "\ufeff")
	clean := []rune(strings.Join(strings.Fields(text), " "))
	if len(clean) > 180 {
		return strings.TrimSpace(string(clean[:179])) + "…"
	}
	return string(clean)
}

func (c *dashboardCron) documents(job cron.Job, limit int, hasAttempt bool) []map[string]any {
	docs := []map[string]any{}
	prefix := "cron_output:" + job.ID + ":"
	if !filepath.IsLocal(job.ID) || job.ID != filepath.Base(job.ID) || job.ID == "." {
		return docs
	}
	dir := filepath.Join(c.store.OutputDir(), job.ID)
	if st, e := os.Lstat(dir); e == nil && st.IsDir() {
		if root, e := os.OpenRoot(dir); e == nil {
			defer root.Close()
			entries, _ := os.ReadDir(dir)
			for i := len(entries) - 1; i >= 0 && len(docs) < limit; i-- {
				entry := entries[i]
				if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".md") {
					continue
				}
				info, e := entry.Info()
				if e != nil || !info.Mode().IsRegular() {
					continue
				}
				stem := strings.TrimSuffix(entry.Name(), ".md")
				stamp, e := time.ParseInLocation("2006-01-02_15-04-05", stem, c.store.Location)
				if e != nil {
					stamp, e = time.Parse("20060102T150405Z", stem)
				}
				if e != nil {
					stamp = info.ModTime()
				}
				preview := cronPreview(root, entry.Name())
				title := preview
				if title == "" {
					title = "Script-only run"
				}
				docs = append(docs, cronDoc(prefix+stem, float64(stamp.UnixMicro())/1e6, title, preview))
			}
		}
	}
	if stamp := cronTimestamp(job.LastRunAt); len(docs) == 0 && !hasAttempt && stamp > 0 {
		title := strings.ToUpper(strings.ReplaceAll(kbText(job.LastStatus), "_", " "))
		if title == "" {
			title = "Script-only run"
		}
		preview := kbText(job.LastError)
		if preview != "" {
			title += " · " + preview
		}
		docs = append(docs, cronDoc(prefix+"latest", stamp, title, preview))
	}
	return docs
}

func cronSessionSpans(row map[string]any, when float64) bool {
	if row == nil {
		return false
	}
	start := cronTimestamp(row["started_at"])
	end := cronTimestamp(row["ended_at"])
	if end == 0 {
		end = cronTimestamp(row["last_active"])
	}
	return when >= start-300 && when <= max(end, start)+300
}

// An agent run normally produces both a session and a document. Pair each
// document with one attempt before merging legacy and runtime session rows.
func mergeCronRuns(job string, limit int, sessions, docs []map[string]any, attempts []cronRunAttempt) []map[string]any {
	byID := map[string]map[string]any{}
	legacy := []map[string]any{}
	for _, s := range sessions {
		if id := kbText(s["cron_execution_id"]); id != "" {
			byID[id] = s
		} else {
			legacy = append(legacy, s)
		}
	}
	matches := func(rows []map[string]any, t float64) bool {
		return slices.ContainsFunc(rows, func(s map[string]any) bool { return cronSessionSpans(s, t) })
	}
	out := append([]map[string]any{}, sessions...)
	used := map[int]bool{}
	for _, doc := range docs {
		ts := cronTimestamp(doc["started_at"])
		best, priority := -1, 10
		for i, a := range attempts {
			if used[i] || a.status == "unknown" || ts+.001 < math.Floor(a.claimed) || a.finished != 0 && ts > a.finished+300 {
				continue
			}
			score := 0
			if a.finished != 0 && ts > a.finished {
				score += 2
			}
			if !cronSessionSpans(byID[a.id], ts) {
				score++
			}
			if score < priority {
				best, priority = i, score
			}
		}
		if best < 0 {
			if !matches(sessions, ts) {
				out = append(out, doc)
			}
			continue
		}
		used[best] = true
		a := attempts[best]
		if byID[a.id] != nil || matches(legacy, ts) {
			continue
		}
		doc["title"] = a.title(kbText(doc["title"]))
		out = append(out, doc)
	}
	for i, a := range attempts {
		if row := byID[a.id]; row != nil {
			if a.status == "cancelled" {
				row["title"] = a.title(kbText(row["title"]))
			}
			continue
		}
		if used[i] || a.status == "unknown" {
			continue
		}
		ts := a.finished
		if ts == 0 {
			ts = a.claimed
		}
		if matches(legacy, ts) {
			continue
		}
		out = append(out, cronDoc(fmt.Sprintf("cron_output:%s:exec:%d", job, i), ts, a.title("Script-only run"), a.reason))
	}
	slices.SortStableFunc(out, func(a, b map[string]any) int {
		return cmp.Compare(cronTimestamp(b["started_at"]), cronTimestamp(a["started_at"]))
	})
	return out[:min(limit, len(out))]
}

func (s *Server) dashboardCronRuns(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	limit, ok := profileQueryInt(w, r, "limit", 20)
	if !ok {
		return
	}
	limit = max(1, min(limit, 100))
	c, job := lookupDashboardCron(w, r)
	if c == nil {
		return
	}
	var sessions []map[string]any
	if safeDashboardStore(c.scope) {
		db, e := store.OpenReadOnly(dashboardStorePath(c.scope))
		if e != nil {
			dashboardFailure(w, 500, "Session store unavailable")
			return
		}
		sessions, e = db.ListCronRuns(job.ID, limit)
		db.Close()
		if e != nil {
			dashboardFailure(w, 500, "Session history unavailable")
			return
		}
	}
	var attempts []cronRunAttempt
	var live *cron.Cancellation
	var claimed float64
	hasAttempt := false
	if _, e := os.Stat(filepath.Join(c.store.Dir(), "executions.db")); e == nil {
		rows, _ := c.store.ListExecutions(&job.ID, 100)
		live, _ = c.store.Inflight(job.ID)
		for _, row := range rows {
			a := cronRunAttempt{id: kbText(row["id"]), status: kbText(row["status"]), reason: kbText(row["error"]), claimed: cronTimestamp(row["claimed_at"]), finished: cronTimestamp(row["finished_at"])}
			if live != nil && a.id == live.ExecutionID {
				claimed = a.claimed
			}
			switch a.status {
			case "completed", "cancelled", "failed", "missed", "unknown":
				if a.status != "unknown" {
					hasAttempt = true
				}
				attempts = append(attempts, a)
			}
		}
	}
	now := float64(time.Now().UnixMicro()) / 1e6
	for _, row := range sessions {
		row["profile"] = c.scope.Name
		row["is_active"] = row["ended_at"] == nil && now-cronTimestamp(row["last_active"]) < 300
		id := kbText(row["cron_execution_id"])
		row["scheduler_owned"] = live != nil && row["ended_at"] == nil && (id == live.ExecutionID || id == "" && claimed > 0 && cronTimestamp(row["started_at"]) >= claimed-5)
	}
	docs := c.documents(job, limit, hasAttempt)
	writeJSON(w, 200, map[string]any{"runs": mergeCronRuns(job.ID, limit, sessions, docs, attempts), "limit": limit})
}
