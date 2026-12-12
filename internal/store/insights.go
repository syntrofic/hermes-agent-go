package store

import (
	"database/sql"
	"encoding/json"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Insights is the common CLI/gateway report. The model totals include
// auxiliary calls. Platforms and notable sessions use the main-loop counters.
type Insights struct {
	Days                                                               int
	Source                                                             string
	GeneratedAt                                                        time.Time
	Sessions                                                           int
	Messages, ToolCalls, UserMessages, AssistantMessages, ToolMessages int64
	Usage                                                              insightTokens
	First, Last, Duration, AvgDuration                                 float64
	Estimated, Actual                                                  float64
	Unknown, Included                                                  int
	Models                                                             []InsightModel
	Platforms                                                          []InsightPlatform
	Tools                                                              []InsightTool
	Skills                                                             []InsightSkill
	SkillLoads, SkillEdits                                             int
	Weekdays                                                           [7]int
	Hours                                                              [24]int
	ActiveDays, Streak                                                 int
	Notable                                                            []InsightNotable
}

type InsightModel struct {
	Name, CostStatus               string
	Sessions                       int
	Usage                          insightTokens
	Reasoning, APICalls, ToolCalls int64
	Cost, Actual                   float64
	HasPricing                     bool
}

type InsightPlatform struct {
	Name                string
	Sessions            int
	Messages, ToolCalls int64
	Usage               insightTokens
}

type InsightTool struct {
	Name       string
	Count      int
	Percentage float64
}
type InsightSkill struct {
	Name                 string
	Loads, Edits         int
	LastUsed, Percentage float64
}
type InsightNotable struct{ Label, Value, Date, ID string }

func (u insightTokens) total() int64 { return u.Input + u.Output + u.Read + u.Write }
func (u *insightTokens) add(v insightTokens) {
	u.Input += v.Input
	u.Output += v.Output
	u.Read += v.Read
	u.Write += v.Write
}

type insightUsage struct {
	insightTokens
	calls, reasoning int64
	estimate, actual float64
}
type insightSession struct {
	id, source, model, provider, base, status string
	start, end                                float64
	messages, tools                           int64
	insightUsage
}

// SessionInsights reads a single SQLite snapshot. Filtering uses the session's
// start time, including archived, automated and hidden conversations.
func (db *DB) SessionInsights(days int, source string, now time.Time) (*Insights, error) {
	report := &Insights{Days: days, Source: source, GeneratedAt: now}
	tx, err := db.beginRead()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	where := " WHERE s.started_at>=?"
	args := []any{float64(now.UnixNano())/1e9 - float64(days)*86400}
	if source != "" {
		var surfaces bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('sessions') WHERE name='created_source')`).Scan(&surfaces); err != nil {
			return nil, err
		}
		if surfaces {
			where += " AND (s.source=? OR (s.source='local' AND s.created_source=?))"
			args = append(args, source, source)
		} else {
			where += " AND s.source=?"
			args = append(args, source)
		}
	}
	rows, err := tx.Query(`SELECT id,source,COALESCE(model,''),started_at,ended_at,
		COALESCE(message_count,0),COALESCE(tool_call_count,0),COALESCE(input_tokens,0),
		COALESCE(output_tokens,0),COALESCE(cache_read_tokens,0),COALESCE(cache_write_tokens,0),
		COALESCE(billing_provider,''),COALESCE(billing_base_url,''),COALESCE(estimated_cost_usd,0),
		COALESCE(actual_cost_usd,0),COALESCE(cost_status,''),COALESCE(api_call_count,0)
		FROM sessions s`+where+` ORDER BY started_at DESC`, args...)
	if err != nil {
		return nil, err
	}
	var sessions []insightSession
	for rows.Next() {
		var s insightSession
		var start, end any
		err = rows.Scan(&s.id, &s.source, &s.model, &start, &end, &s.messages, &s.tools, &s.Input, &s.Output, &s.Read, &s.Write, &s.provider, &s.base, &s.estimate, &s.actual, &s.status, &s.calls)
		if err != nil {
			rows.Close()
			return nil, err
		}
		s.start, _ = CoerceEpoch(start)
		s.end, _ = CoerceEpoch(end)
		sessions = append(sessions, s)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	report.Sessions = len(sessions)
	if report.Sessions == 0 {
		return report, nil
	}
	if err = report.messageUsage(tx, where, args); err != nil {
		return nil, err
	}
	prices := &insightCatalog{dir: filepath.Dir(db.Path)}
	if err = report.modelUsage(tx, where, args, sessions, prices); err != nil {
		return nil, err
	}
	report.aggregate(sessions, prices)
	report.notableSessions(sessions)
	return report, nil
}

func (r *Insights) messageUsage(tx *sql.Tx, where string, args []any) error {
	type toolKey struct{ session, name string }
	results, calls := map[toolKey]int{}, map[toolKey]int{}
	skills := map[string]int{}
	rows, err := tx.Query(`SELECT m.session_id,m.role,m.tool_name,m.tool_calls,m.timestamp FROM messages m
		JOIN sessions s ON m.session_id=s.id`+where+` AND m.role IN ('tool','user','assistant')`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, role string
		var tool, payload sql.NullString
		var timestamp any
		if err := rows.Scan(&id, &role, &tool, &payload, &timestamp); err != nil {
			return err
		}
		switch role {
		case "user":
			r.UserMessages++
			continue
		case "tool":
			r.ToolMessages++
			if tool.Valid {
				results[toolKey{id, tool.String}]++
			}
			continue
		case "assistant":
			r.AssistantMessages++
		}
		if !payload.Valid {
			continue
		}
		var items []any
		if json.Unmarshal([]byte(payload.String), &items) != nil {
			continue
		}
		for _, item := range items {
			entry, _ := item.(map[string]any)
			fn, _ := entry["function"].(map[string]any)
			name, _ := fn["name"].(string)
			if name == "" {
				continue
			}
			calls[toolKey{id, name}]++
			if name != "skill_view" && name != "skill_manage" {
				continue
			}
			params, _ := fn["arguments"].(map[string]any)
			if encoded, ok := fn["arguments"].(string); ok {
				if json.Unmarshal([]byte(encoded), &params) != nil {
					continue
				}
			}
			skill, _ := params["name"].(string)
			if strings.TrimSpace(skill) == "" {
				continue
			}
			idx, ok := skills[skill]
			if !ok {
				idx = len(r.Skills)
				skills[skill] = idx
				r.Skills = append(r.Skills, InsightSkill{Name: skill})
			}
			row := &r.Skills[idx]
			if name == "skill_view" {
				row.Loads++
				r.SkillLoads++
			} else {
				row.Edits++
				r.SkillEdits++
			}
			stamp, _ := CoerceEpoch(timestamp)
			row.LastUsed = max(stamp, row.LastUsed)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	// Gateway tool results and assistant call JSON describe the same calls.
	// Reconcile each (session, tool) before summing across conversations.
	for k, n := range calls {
		results[k] = max(n, results[k])
	}
	byName := map[string]int{}
	total := 0
	for key, n := range results {
		byName[key.name] += n
		total += n
	}
	for name, n := range byName {
		r.Tools = append(r.Tools, InsightTool{name, n, float64(n) / float64(total) * 100})
	}
	sort.Slice(r.Tools, func(i, j int) bool {
		a, b := r.Tools[i], r.Tools[j]
		if a.Count == b.Count {
			return a.Name < b.Name
		}
		return a.Count > b.Count
	})
	for i, s := range r.Skills {
		r.Skills[i].Percentage = float64(s.Loads+s.Edits) / float64(r.SkillLoads+r.SkillEdits) * 100
	}
	sort.Slice(r.Skills, func(i, j int) bool {
		a, b := r.Skills[i], r.Skills[j]
		if a.Loads+a.Edits != b.Loads+b.Edits {
			return a.Loads+a.Edits > b.Loads+b.Edits
		}
		if a.Loads != b.Loads {
			return a.Loads > b.Loads
		}
		if a.LastUsed != b.LastUsed {
			return a.LastUsed > b.LastUsed
		}
		return a.Name > b.Name
	})
	return nil
}

func (r *Insights) modelUsage(tx *sql.Tx, where string, args []any, sessions []insightSession, prices *insightCatalog) error {
	indices := map[string]int{}
	seen := map[[2]string]bool{}
	byID := map[string]insightUsage{}
	modelRow := func(model string) *InsightModel {
		if model == "" {
			model = "unknown"
		}
		name := model[strings.LastIndex(model, "/")+1:]
		i, ok := indices[name]
		if !ok {
			i = len(r.Models)
			indices[name] = i
			r.Models = append(r.Models, InsightModel{Name: name, CostStatus: "unknown"})
		}
		return &r.Models[i]
	}
	accumulate := func(id, model, provider, base, status string, u insightUsage, stored bool) {
		row := modelRow(model)
		key := [2]string{id, row.Name}
		if !seen[key] {
			seen[key] = true
			row.Sessions++
		}
		row.Usage.add(u.insightTokens)
		row.Reasoning += u.reasoning
		row.APICalls += u.calls
		price := prices.lookup(model, provider, base)
		row.HasPricing = row.HasPricing || price.known
		if !stored {
			u.estimate, status = price.cost(u.insightTokens)
		}
		if status == "" {
			status = "unknown"
		}
		row.CostStatus = status
		row.Cost += u.estimate
		row.Actual += u.actual
	}
	var hasUsage bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='session_model_usage')`).Scan(&hasUsage); err != nil {
		return err
	}
	if hasUsage {
		rows, err := tx.Query(`SELECT u.session_id,u.model,u.billing_provider,u.billing_base_url,
			u.input_tokens,u.output_tokens,u.cache_read_tokens,u.cache_write_tokens,u.reasoning_tokens,u.api_call_count,
			u.estimated_cost_usd,u.actual_cost_usd,COALESCE(u.cost_status,''),COALESCE(u.cost_source,'')
			FROM session_model_usage u JOIN sessions s ON s.id=u.session_id`+where, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, model, provider, base, status, source string
			var u insightUsage
			err = rows.Scan(&id, &model, &provider, &base, &u.Input, &u.Output, &u.Read, &u.Write, &u.reasoning, &u.calls, &u.estimate, &u.actual, &status, &source)
			if err != nil {
				return err
			}
			group := byID[id]
			group.add(u.insightTokens)
			group.calls += u.calls
			group.actual += u.actual
			group.estimate += u.estimate
			byID[id] = group
			accumulate(id, model, provider, base, status, u, status != "" || source != "")
		}
		if err = rows.Err(); err != nil {
			return err
		}
	}
	for _, s := range sessions {
		// Add only the unattributed residual from the legacy aggregate.
		total := byID[s.id]
		res := insightUsage{
			insightTokens: insightTokens{max(0, s.Input-total.Input), max(0, s.Output-total.Output), max(0, s.Read-total.Read), max(0, s.Write-total.Write)},
			calls:         max(0, s.calls-total.calls), estimate: math.Max(0, s.estimate-total.estimate), actual: math.Max(0, s.actual-total.actual),
		}
		if res.total() != 0 || res.calls != 0 || res.estimate != 0 || res.actual != 0 {
			accumulate(s.id, s.model, s.provider, s.base, s.status, res, true)
		}
	}
	for _, s := range sessions {
		if s.tools != 0 {
			modelRow(s.model).ToolCalls += s.tools
		}
	}
	sort.SliceStable(r.Models, func(i, j int) bool {
		a, b := r.Models[i], r.Models[j]
		if a.Usage.total() == b.Usage.total() {
			return a.Sessions > b.Sessions
		}
		return a.Usage.total() > b.Usage.total()
	})
	return nil
}

func (r *Insights) aggregate(sessions []insightSession, prices *insightCatalog) {
	platforms := map[string]int{}
	active := map[int64]bool{}
	durations := 0
	for _, s := range sessions {
		r.Messages += s.messages
		r.ToolCalls += s.tools
		r.Actual += s.actual
		cost, status := prices.lookup(s.model, s.provider, s.base).cost(s.insightTokens)
		switch status {
		case "unknown":
			r.Unknown++
		case "included":
			r.Included++
		}
		if len(r.Models) == 0 {
			r.Estimated += cost
			r.Usage.add(s.insightTokens)
		}
		if s.source == "" {
			s.source = "unknown"
		}
		idx, ok := platforms[s.source]
		if !ok {
			idx = len(r.Platforms)
			platforms[s.source] = idx
			r.Platforms = append(r.Platforms, InsightPlatform{Name: s.source})
		}
		platform := &r.Platforms[idx]
		platform.Sessions++
		platform.Messages += s.messages
		platform.ToolCalls += s.tools
		platform.Usage.add(s.insightTokens)
		if s.start == 0 {
			continue
		}
		if r.First == 0 || s.start < r.First {
			r.First = s.start
		}
		r.Last = max(r.Last, s.start)
		if s.end > s.start {
			r.Duration += s.end - s.start
			durations++
		}
		stamp := time.Unix(int64(s.start), 0).Local()
		r.Weekdays[(int(stamp.Weekday())+6)%7]++
		r.Hours[stamp.Hour()]++
		year, month, day := stamp.Date()
		active[time.Date(year, month, day, 0, 0, 0, 0, time.UTC).Unix()/86400] = true
	}
	if durations > 0 {
		r.AvgDuration = r.Duration / float64(durations)
	}
	for _, m := range r.Models {
		r.Estimated += m.Cost
		r.Usage.add(m.Usage)
	}
	sort.SliceStable(r.Platforms, func(i, j int) bool { return r.Platforms[i].Sessions > r.Platforms[j].Sessions })
	r.ActiveDays = len(active)
	for d := range active {
		if active[d-1] {
			continue
		}
		streak := 1
		for active[d+int64(streak)] {
			streak++
		}
		r.Streak = max(r.Streak, streak)
	}
}
