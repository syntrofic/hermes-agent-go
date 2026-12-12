package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/cron"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// CronjobManage dispatches cronjob_manage against the selected profile.
func CronjobManage(args map[string]any, env Env) string {
	action := strings.TrimSpace(strings.ToLower(argString(args, "action", "")))
	if action == "" {
		return cronjobErr("action is required")
	}
	hermesHome := strings.TrimSpace(env.HermesHome)
	if hermesHome == "" {
		hermesHome = home.Dir()
	}
	store := cron.NewStore(hermesHome)
	store.Location = time.Local
	if action == "create" || action == "update" {
		if err := cron.CheckPrompt(argString(args, "prompt", "")); err != nil {
			return cronjobErr(err.Error())
		}
	}
	if action != "create" && action != "list" && argString(args, "job_id", "") == "" {
		return cronjobErr(fmt.Sprintf("job_id is required for action '%s'", action))
	}

	switch action {
	case "create":
		return cronjobCreate(store, args)
	case "list":
		return cronjobList(store, args)
	case "remove":
		return cronjobMutate(store, args, func(ref string) (cron.Job, error) {
			return store.Remove(ref)
		}, "removed")
	case "pause":
		return cronjobMutate(store, args, func(ref string) (cron.Job, error) {
			return store.Pause(ref)
		}, "paused")
	case "resume":
		return cronjobMutate(store, args, func(ref string) (cron.Job, error) {
			return store.Resume(ref)
		}, "resumed")
	case "run", "run_now", "trigger":
		res, err := store.RunManual(context.Background(), argString(args, "job_id", ""), argString(args, "prompt", ""), nil)
		if err != nil {
			return cronjobErr(err.Error())
		}
		j := formatCronJob(res.Job)
		j["executed"], j["execution_success"] = res.ExecutionID != "", res.Success
		if res.Skipped != "" {
			j["execution_skipped"] = res.Skipped
		}
		if res.Error != "" {
			j["execution_error"] = res.Error
		}
		return officialJSON(map[string]any{"success": true, "job": j})
	case "cancel":
		j, err := store.Resolve(argString(args, "job_id", ""))
		if err != nil {
			return cronjobErr(err.Error())
		}
		rec, err := store.CancelRun(j.ID, argString(args, "reason", ""))
		if err != nil {
			return cronjobErr(err.Error())
		}
		out := map[string]any{"success": true, "job": formatCronJob(j), "cancelled": rec != nil, "execution_id": nil, "detail": "No run of this job is in flight — nothing to cancel."}
		if rec != nil {
			out["execution_id"], out["pid"], out["status"] = rec.ExecutionID, rec.PID, rec.Status
			out["detail"] = "Cancel requested; the run stops at its next cancel check."
		}
		return officialJSON(out)
	case "update":
		return cronjobUpdate(store, args)
	default:
		return cronjobErr(fmt.Sprintf("Unknown cron action '%s'", argString(args, "action", "")))
	}
}

func cronjobUpdate(s *cron.Store, args map[string]any) string {
	ref := argString(args, "job_id", "")
	resolved, err := s.Resolve(ref)
	if err != nil {
		return cronjobErr(err.Error())
	}
	fields := map[string]any{}
	for _, k := range []string{"name", "deliver", "failure_deliver", "schedule", "prompt", "pinned", "model", "provider", "reasoning_effort", "enabled_toolsets", "context_from", "attach_to_session", "script", "monitor_script", "monitor_url", "workdir", "no_agent", "continuity", "catch_up", "wrap_response", "timezone", "grace_minutes"} {
		if args[k] != nil {
			fields[k] = args[k]
		}
	}
	if strings.TrimSpace(argString(args, "name", "")) == "" {
		delete(fields, "name")
	}
	if args["repeat"] != nil {
		fields["repeat"] = argInt(args, "repeat", 0)
	}
	opts := cron.EditOptions{Fields: fields}
	if fields["pinned"] == true {
		cfg, err := config.LoadUser(filepath.Join(s.Home, "config.yaml"))
		if err != nil {
			return cronjobErr(err.Error())
		}
		opts.MainModel, _ = cfg.M["model"].(string)
		if v, ok := config.GetNested(cfg, []string{"model", "default"}); ok {
			opts.MainModel, _ = v.(string)
		}
		if v, ok := config.GetNested(cfg, []string{"model", "provider"}); ok {
			opts.MainProvider, _ = v.(string)
		}
	}
	if args["skills"] != nil {
		opts.ReplaceSkills = stringListArg(args, "skills")
		opts.ClearSkills = len(opts.ReplaceSkills) == 0
	} else if sk := argString(args, "skill", ""); sk != "" {
		opts.ReplaceSkills = []string{sk}
	}
	// Apply a rename to the stable ID, even if the name changes concurrently.
	_, err = s.Edit(resolved.ID, opts)
	if err != nil {
		return cronjobErr(err.Error())
	}
	j, err := s.Get(resolved.ID)
	if err != nil {
		return cronjobErr(err.Error())
	}
	return officialJSON(map[string]any{"success": true, "job": formatCronJob(j)})
}

func cronjobErr(msg string) string {
	return officialJSON(map[string]any{"success": false, "error": msg})
}

func cronjobCreate(store *cron.Store, args map[string]any) string {
	prompt := strings.TrimSpace(argString(args, "prompt", ""))
	script := strings.TrimSpace(argString(args, "script", ""))
	schedule := strings.TrimSpace(argString(args, "schedule", ""))
	if schedule == "" {
		return cronjobErr("schedule is required for create")
	}
	skills := stringListArg(args, "skills")
	if sk := strings.TrimSpace(argString(args, "skill", "")); sk != "" {
		skills = append([]string{sk}, skills...)
	}
	noAgent := argBool(args, "no_agent", false)
	if noAgent {
		if script == "" {
			return cronjobErr("create with no_agent=True requires a script — the script is the job. In no_agent mode the LLM is skipped entirely: prompt and skills are ignored, non-empty stdout is delivered verbatim, empty stdout sends nothing (watchdog pattern), and a non-zero exit or timeout sends an error alert.")
		}
	} else if prompt == "" && len(skills) == 0 && script == "" {
		return cronjobErr("create requires either prompt or at least one skill")
	}
	opts := cron.CreateOpts{
		Prompt:   prompt,
		Name:     strings.TrimSpace(argString(args, "name", "")),
		Schedule: schedule,
		Skills:   skills,
		Model:    strings.TrimSpace(argString(args, "model", "")),
		Provider: strings.TrimSpace(argString(args, "provider", "")),
		Deliver:  strings.TrimSpace(argString(args, "deliver", "")),
		Script:   script,
		Workdir:  strings.TrimSpace(argString(args, "workdir", "")),
		Timezone: strings.TrimSpace(argString(args, "timezone", "")),
		NoAgent:  noAgent,
		Paused:   argBool(args, "paused", false),
	}
	if args["enabled_toolsets"] != nil {
		opts.EnabledToolsets = append([]string{}, stringListArg(args, "enabled_toolsets")...)
	}
	if catchUp, ok := args["catch_up"].(bool); ok {
		opts.CatchUp = &catchUp
	}
	fields := map[string]any{}
	if n := argInt(args, "repeat", 0); n > 0 {
		fields["repeat"] = n
	}
	for _, key := range []string{"continuity", "context_from", "failure_deliver", "wrap_response", "attach_to_session", "reasoning_effort"} {
		if args[key] != nil {
			fields[key] = args[key]
		}
	}
	if len(fields) > 0 {
		opts.Initial = &cron.EditOptions{Fields: fields}
	}
	job, err := store.Create(opts)
	if err != nil {
		return cronjobErr(err.Error())
	}
	msg := fmt.Sprintf("Cron job '%s' created.", job.Name)
	if !job.Enabled {
		msg += " Created PAUSED — resume to schedule, or explicitly run now."
	}
	return officialJSON(map[string]any{
		"success":     true,
		"job_id":      job.ID,
		"name":        job.Name,
		"skill":       job.Skill,
		"skills":      job.Skills,
		"schedule":    job.ScheduleDisplay,
		"deliver":     job.Deliver,
		"next_run_at": job.NextRunAt,
		"job":         formatCronJob(job),
		"message":     msg,
	})
}

func cronjobList(store *cron.Store, args map[string]any) string {
	includeDisabled := argBool(args, "include_disabled", false)
	jobs, err := store.List()
	if err != nil {
		return cronjobErr(err.Error())
	}
	var out []any
	for _, j := range jobs {
		if !includeDisabled && !j.Enabled {
			continue
		}
		out = append(out, formatCronJob(j))
	}
	if out == nil {
		out = []any{}
	}
	return officialJSON(map[string]any{"success": true, "count": len(out), "jobs": out})
}

func cronjobMutate(store *cron.Store, args map[string]any, fn func(string) (cron.Job, error), verb string) string {
	ref := strings.TrimSpace(argString(args, "job_id", ""))
	if ref == "" {
		return cronjobErr(fmt.Sprintf("job_id is required for action '%s'", verb))
	}
	job, err := fn(ref)
	if err != nil {
		return cronjobErr(err.Error())
	}
	return officialJSON(map[string]any{
		"success": true,
		"job_id":  job.ID,
		"name":    job.Name,
		"message": fmt.Sprintf("Cron job '%s' %s.", job.Name, verb),
		"job":     formatCronJob(job),
	})
}

func formatCronJob(j cron.Job) map[string]any {
	preview := []rune(j.Prompt)
	if len(preview) > 100 {
		preview = append(preview[:100], '.', '.', '.')
	}
	view := map[string]any{
		"job_id": j.ID, "prompt_preview": string(preview), "model": j.Model, "provider": j.Provider,
		"pinned": j.Model != nil, "base_url": j.BaseURL, "last_error": j.LastError,
		"id":            j.ID,
		"name":          j.Name,
		"prompt":        j.Prompt,
		"skills":        j.Skills,
		"skill":         j.Skill,
		"schedule":      j.ScheduleDisplay,
		"enabled":       j.Enabled,
		"state":         j.State,
		"next_run_at":   j.NextRunAt,
		"last_run_at":   j.LastRunAt,
		"last_status":   j.LastStatus,
		"deliver":       j.Deliver,
		"created_at":    j.CreatedAt,
		"paused_at":     j.PausedAt,
		"paused_reason": j.PausedReason,
	}
	for k, v := range map[string]any{"script": j.Script, "monitor_script": j.MonitorScript, "monitor_url": j.MonitorURL, "monitor_state": j.MonitorState, "workdir": j.Workdir, "timezone": j.Timezone, "grace_minutes": j.GraceMinutes} {
		if v != nil {
			view[k] = v
		}
	}
	if j.NoAgent {
		view["no_agent"] = true
	}
	for _, key := range []string{"reasoning_effort", "interpreter", "context_from", "enabled_toolsets", "catch_up", "failure_deliver", "wrap_response"} {
		var v any
		if raw, ok := j.Extra[key]; ok && json.Unmarshal(raw, &v) == nil {
			view[key] = v
		}
	}
	return view
}

func stringListArg(args map[string]any, key string) []string {
	raw, ok := args[key]
	if !ok || raw == nil {
		return nil
	}
	switch t := raw.(type) {
	case []any:
		var out []string
		for _, v := range t {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	case []string:
		return t
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return nil
		}
		return []string{s}
	default:
		return nil
	}
}
