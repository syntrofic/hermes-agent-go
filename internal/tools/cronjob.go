package tools

import (
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/cron"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// CronjobManage is official cronjob_manage (create/list/remove/pause/resume/update subset).
// Manual run/cancel and gateway registration remain deferred.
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
	case "run", "run_now", "trigger", "cancel":
		return cronjobErr(fmt.Sprintf("action '%s' is not implemented yet in hermes-agent-go (manual fire/cancel needs the live gateway runner).", action))
	case "update":
		return cronjobErr("action 'update' is not implemented yet in hermes-agent-go.")
	default:
		return cronjobErr(fmt.Sprintf("Unknown cron action '%s'", argString(args, "action", "")))
	}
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
	return map[string]any{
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
