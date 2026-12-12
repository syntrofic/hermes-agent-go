package cron

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// EditOptions preserves the distinction between omitted values and explicit clears.
type EditOptions struct {
	// ValidateRecord sees the final record under the write lock, so concurrent
	// provider and endpoint edits cannot evade the effective-pair check.
	ValidateRecord                         func(map[string]any) error
	ProtectEmptyAllowlist                  bool
	Fields                                 map[string]any
	ReplaceSkills, AddSkills, RemoveSkills []string
	ClearSkills                            bool
	MainModel, MainProvider                string
}

func cleanList(values any) []string {
	list := []string{}
	add := func(v string) {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(list, v) {
			list = append(list, v)
		}
	}
	switch xs := values.(type) {
	case []any:
		for _, v := range xs {
			add(asString(v))
		}
	case []string:
		for _, v := range xs {
			add(v)
		}
	case string:
		add(xs)
	}
	return list
}

func editSkills(j map[string]any, opts EditOptions) []string {
	list := cleanList(j["skills"])
	if len(list) == 0 {
		list = cleanList(j["skill"])
	}
	switch {
	case opts.ClearSkills:
		list = []string{}
	case opts.ReplaceSkills != nil:
		list = cleanList(opts.ReplaceSkills)
	default:
		list = slices.DeleteFunc(list, func(s string) bool { return slices.Contains(opts.RemoveSkills, s) })
		list = cleanList(append(list, opts.AddSkills...))
	}
	j["skills"], j["skill"] = list, nil
	if len(list) > 0 {
		j["skill"] = list[0]
	}
	return list
}

func optionalText(v string) any {
	if v = strings.TrimSpace(v); v != "" {
		return v
	}
	return nil
}

// Edit modifies the original record under a single jobs lock. Unknown keys,
// including scheduler bookkeeping, survive edits to unrelated fields.
func (s *Store) Edit(ref string, opt EditOptions) (map[string]any, error) {
	var out map[string]any
	err := s.RewriteJobsRaw(func(jobs []map[string]any) ([]map[string]any, error) {
		i, err := rawJobIndex(jobs, ref)
		if err != nil {
			return nil, err
		}
		if i < 0 {
			return nil, JobNotFoundError(ref)
		}
		j := jobs[i]
		if err := s.applyEdit(j, opt); err != nil {
			return nil, err
		}
		out = j
		return jobs, nil
	})
	if out != nil {
		out["name"] = displayName(out)
	}
	return out, err
}

func (s *Store) applyEdit(j map[string]any, opt EditOptions) error {
	v := opt.Fields
	if len(v) == 0 && !opt.ClearSkills && opt.ReplaceSkills == nil && len(opt.AddSkills)+len(opt.RemoveSkills) == 0 {
		return errors.New("No updates provided.")
	}
	prev := jobFromMap(j)
	skills := editSkills(j, opt)
	for _, k := range []string{"prompt", "name", "deliver", "wrap_response", "catch_up", "no_agent"} {
		if value, ok := v[k]; ok {
			j[k] = value
		}
	}
	if j["wrap_response"] == "inherit" {
		j["wrap_response"] = nil
	}
	for _, k := range []string{"model", "provider", "base_url", "script", "monitor_script", "monitor_url", "interpreter", "failure_deliver", "workdir", "timezone"} {
		if value, ok := v[k]; ok {
			j[k] = optionalText(asString(value))
		}
	}
	if pinned, ok := v["pinned"].(bool); ok && v["model"] == nil {
		if !pinned {
			j["provider"], j["model"] = nil, nil
		} else if asString(j["model"]) == "" {
			j["provider"], j["model"] = optionalText(opt.MainProvider), optionalText(opt.MainModel)
		}
	}
	if level, ok := v["reasoning_effort"].(string); ok {
		x := strings.ToLower(strings.TrimSpace(level))
		switch x {
		case "false", "disabled":
			x = "none"
		case "", "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra":
		default:
			return fmt.Errorf("Invalid reasoning_effort %s. Valid levels: none, minimal, low, medium, high, xhigh, max, ultra (empty string clears the override).", pyval.Repr(level))
		}
		j["reasoning_effort"] = optionalText(x)
	}
	if tools, ok := v["enabled_toolsets"]; ok {
		if tools != nil {
			j["enabled_toolsets"] = cleanList(tools)
		} else if !opt.ProtectEmptyAllowlist || j["enabled_toolsets"] == nil || len(cleanList(j["enabled_toolsets"])) > 0 {
			j["enabled_toolsets"] = nil
		}
	}
	if attach, ok := v["attach_to_session"].(bool); ok {
		j["attach_to_session"] = attach
	}
	if refs, ok := v["context_from"]; ok {
		j["context_from"] = cleanList(refs)
	}
	if continuity, ok := v["continuity"].(bool); ok {
		refs := cleanList(j["context_from"])
		isSelf := func(ref string) bool { return strings.EqualFold(ref, "self") }
		if !continuity {
			refs = slices.DeleteFunc(refs, isSelf)
		} else if !slices.ContainsFunc(refs, isSelf) {
			refs = append(refs, "self")
		}
		j["context_from"] = nil
		if len(refs) > 0 {
			j["context_from"] = refs
		}
	}
	if v["context_from"] != nil || v["continuity"] != nil {
		refs := cleanList(j["context_from"])
		for _, ref := range refs {
			if strings.EqualFold(ref, "self") {
				continue
			}
			if _, err := s.Get(ref); err != nil {
				return fmt.Errorf("context_from job '%s' not found. Use cronjob(action='list') to see available jobs.", ref)
			}
		}
		if len(refs) == 0 {
			j["context_from"] = nil
		}
	}
	script := asString(j["script"])
	for _, k := range []string{"script", "monitor_script"} {
		if asString(v[k]) != "" {
			if err := ValidateScriptPath(s.Home, asString(v[k]), true); err != nil {
				return err
			}
			if issue := s.scriptIssue(asString(v[k])); issue != "" {
				return errors.New(issue)
			}
		}
	}
	if v["script"] != nil || v["prompt"] != nil {
		if err := CheckGatewayLifecycle(asString(j["prompt"]), script, s.Home); err != nil {
			return err
		}
	}
	if asString(v["workdir"]) != "" {
		wd, err := ValidateWorkdir(asString(v["workdir"]))
		if err != nil {
			return err
		}
		j["workdir"] = wd
	}
	if j["no_agent"] == true && script == "" {
		if v["no_agent"] == true {
			return errors.New("Cannot set no_agent=True on a job without a script. Set `script` in the same update, or on the job first.")
		}
		return errors.New(NoAgentNeedsScript)
	}
	if j["monitor_url"] != nil && j["monitor_script"] != nil {
		return errors.New("monitor_script and monitor_url are mutually exclusive — clear one before setting the other.")
	}
	if j["no_agent"] == true && (j["monitor_url"] != nil || j["monitor_script"] != nil) {
		return MonitorNoAgentError()
	}
	if script == "" && asString(j["prompt"]) == "" && len(skills) == 0 {
		return errors.New(EmptyPayloadError)
	}
	if tz := asString(v["timezone"]); tz != "" {
		if _, err := time.LoadLocation(tz); err != nil || tz == "Local" {
			return fmt.Errorf("Unknown timezone %s. Use an IANA key from `zoneinfo.available_timezones()`, e.g. 'Asia/Hong_Kong'.", pyval.Repr(tz))
		}
	}
	if raw, ok := v["grace_minutes"]; ok {
		grace, err := normalizeGrace(raw)
		if err != nil {
			return err
		}
		if grace != nil && prev.Schedule.Kind != "cron" {
			return errors.New("grace_minutes only applies to cron schedules.")
		}
		j["grace_minutes"] = grace
	}
	if v["timezone"] != nil || v["grace_minutes"] != nil {
		for _, k := range []string{"timezone", "grace_minutes"} {
			if j[k] == nil {
				delete(j, k)
			}
		}
	}
	now := s.now()
	sched := prev.Schedule
	if raw, ok := v["schedule"].(string); ok {
		var err error
		sched, err = ParseSchedule(raw, now, s.loc())
		if err != nil {
			return err
		}
		if prev.State == "completed" || prev.State == "error" && prev.Schedule.Kind == "once" {
			return fmt.Errorf("Cannot activate terminal cron job '%s' through update_job; use cron resume --run-now or --at.", displayName(j))
		}
		j["schedule"], j["schedule_display"] = sched, sched.Display
		if prev.State != "paused" {
			j["state"], j["enabled"] = "scheduled", true
		}
		delete(j, "quota_hold_until")
		delete(j, "quota_hold_cron_expr")
	}
	repeat, _ := j["repeat"].(map[string]any)
	if repeat == nil {
		repeat = map[string]any{}
	}
	if n, ok := v["repeat"].(int); ok {
		repeat["times"] = nil
		if n > 0 {
			repeat["times"] = n
		}
		j["repeat"] = repeat
	} else if sched.Kind != prev.Schedule.Kind {
		if sched.Kind == "once" && repeat["times"] == nil {
			repeat["times"] = 1
			j["repeat"] = repeat
		} else if prev.Schedule.Kind == "once" && repeat["times"] == float64(1) {
			repeat["times"] = nil
			j["repeat"] = repeat
		}
	}
	if repeat["completed"] == nil && j["repeat"] != nil {
		repeat["completed"] = 0
	}
	refresh := v["schedule"] != nil || v["timezone"] != nil
	if refresh {
		delete(j, "pending_slot")
	}
	if j["state"] != "paused" && (refresh || j["enabled"] != false && asString(j["next_run_at"]) == "") {
		next, past := NextRun(sched, now, jobLocation(Job{Timezone: j["timezone"]}, s.loc()))
		if past && v["schedule"] != nil {
			return OneshotPastGraceError(sched.RunAt)
		}
		if next != "" {
			j["next_run_at"] = next
		}
	}
	if enabled, ok := v["enabled"].(bool); ok {
		if !enabled {
			j["enabled"], j["state"], j["paused_at"] = false, "paused", formatISO(now.UTC())
		} else if prev.State == "paused" || !prev.Enabled {
			if IsTerminalJob(prev) {
				return fmt.Errorf("Cannot activate terminal cron job '%s' through update_job; use cron resume --run-now or --at.", displayName(j))
			}
			next, past := NextRun(sched, now, jobLocation(Job{Timezone: j["timezone"]}, s.loc()))
			if past || next == "" {
				return InvalidScheduleError(sched.Display)
			}
			j["enabled"], j["state"], j["paused_at"], j["paused_reason"], j["next_run_at"] = true, "scheduled", nil, nil, next
		}
	}
	if opt.ValidateRecord != nil {
		return opt.ValidateRecord(j)
	}
	return nil
}
