package cron

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// jobDefinitionFields mirrors cron.job_definition.JOB_DEFINITION_FIELDS.
var jobDefinitionFields = map[string]bool{
	"name": true, "prompt": true, "skills": true, "skill": true, "model": true,
	"provider": true, "base_url": true, "script": true, "no_agent": true,
	"monitor_script": true, "monitor_url": true, "context_from": true,
	"schedule": true, "schedule_display": true, "deliver": true, "origin": true,
	"enabled_toolsets": true, "workdir": true, "attach_to_session": true,
	"reasoning_effort": true, "failure_deliver": true, "timezone": true,
	"grace_minutes": true, "catch_up": true, "wrap_response": true,
}

// ImportJobDefinitions is cron.job_definition.import_job_definitions:
// merge shipped (id -> authored record) into home's cron store under lock semantics.
// Unknown ids arrive paused with pausedReason; known ids keep scheduler state.
func ImportJobDefinitions(home string, shipped map[string]map[string]any, pausedReason string) error {
	s := NewStore(home)
	if err := s.EnsureDirs(); err != nil {
		return err
	}
	f, err := s.Load()
	if err != nil {
		return err
	}
	now := formatISO(s.now().UTC())
	pending := map[string]map[string]any{}
	for id, job := range shipped {
		pending[id] = job
	}
	merged := make([]Job, 0, len(f.Jobs)+len(pending))
	for _, local := range f.Jobs {
		incoming, ok := pending[local.ID]
		if !ok {
			merged = append(merged, local)
			continue
		}
		delete(pending, local.ID)
		out, err := mergeJobDefinition(local, incoming, s)
		if err != nil {
			return err
		}
		merged = append(merged, out)
	}
	for id, incoming := range pending {
		seed := map[string]any{
			"id":            id,
			"enabled":       false,
			"state":         "paused",
			"paused_at":     now,
			"paused_reason": pausedReason,
			"created_at":    now,
			"next_run_at":   nil,
		}
		for k, v := range incoming {
			seed[k] = v
		}
		seed["id"] = id
		seed["enabled"] = false
		seed["state"] = "paused"
		seed["paused_at"] = now
		seed["paused_reason"] = pausedReason
		seed["created_at"] = now
		if seed["next_run_at"] == nil {
			seed["next_run_at"] = nil
		}
		out, err := mergeJobDefinition(jobFromMap(seed), incoming, s)
		if err != nil {
			return err
		}
		// Ensure pause markers stick after merge (authored may carry enabled=true).
		out.Enabled = false
		out.State = "paused"
		out.PausedAt = now
		out.PausedReason = pausedReason
		out.NextRunAt = nil
		if out.CreatedAt == "" {
			out.CreatedAt = now
		}
		merged = append(merged, out)
	}
	f.Jobs = merged
	return s.Save(f)
}

// LoadJobsFile reads a jobs.json into id->raw map (for distribution merge).
func LoadJobsFile(path string) (map[string]map[string]any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var wrapper struct {
		Jobs []map[string]any `json:"jobs"`
	}
	if err := json.Unmarshal(raw, &wrapper); err != nil {
		return nil, fmt.Errorf("corrupt jobs.json: %w", err)
	}
	out := map[string]map[string]any{}
	for _, j := range wrapper.Jobs {
		id, _ := j["id"].(string)
		if id == "" {
			continue
		}
		out[id] = j
	}
	return out, nil
}

func mergeJobDefinition(local Job, authored map[string]any, s *Store) (Job, error) {
	name := local.Name
	if n, ok := authored["name"].(string); ok && n != "" {
		name = n
	}
	id := local.ID
	if id == "" {
		if x, ok := authored["id"].(string); ok {
			id = x
		}
	}
	// Start from local JSON round-trip so unknown fields we track are preserved via typed fields.
	base := jobToMap(local)
	for k, v := range authored {
		if jobDefinitionFields[k] {
			base[k] = v
		}
	}
	// repeat: completed from local, times from authored
	rep := map[string]any{"completed": local.Repeat.Completed, "times": nil}
	if local.Repeat.Times != nil {
		rep["times"] = *local.Repeat.Times
	}
	if ar, ok := authored["repeat"].(map[string]any); ok {
		if t, ok := ar["times"]; ok {
			rep["times"] = t
		}
	}
	base["repeat"] = rep
	base["id"] = id

	// Parse schedule if shipped as string.
	if sched, ok := base["schedule"].(string); ok {
		parsed, err := ParseSchedule(sched, s.now(), s.loc())
		if err != nil {
			return Job{}, fmt.Errorf("cron job %q: %w", nameOrID(name, id), err)
		}
		base["schedule"] = parsed
		if _, has := authored["schedule_display"]; !has {
			base["schedule_display"] = parsed.Display
		}
	}

	out := jobFromMap(base)
	out.ID = id

	oldSched := local.Schedule
	newSched := out.Schedule
	oldTZ := fmt.Sprint(local.Timezone)
	newTZ := fmt.Sprint(out.Timezone)
	schedChanged := oldSched != newSched || oldTZ != newTZ
	if schedChanged {
		// Drop pending_slot / quota hold equivalents — typed Job has no pending_slot field.
		if isJobRunnable(out) {
			next, past := NextRun(out.Schedule, s.now(), jobLocation(out, s.loc()))
			if past && out.Schedule.Kind == "once" {
				return Job{}, fmt.Errorf("cron job %q: one-shot schedule is in the past", nameOrID(name, id))
			}
			if next == "" {
				return Job{}, fmt.Errorf("cron job %q: %w", nameOrID(name, id), InvalidScheduleError(out.Schedule.Display))
			}
			out.NextRunAt = next
		} else {
			out.NextRunAt = nil
		}
	}
	return out, nil
}

func nameOrID(name, id string) string {
	if name != "" {
		return name
	}
	return id
}

func isJobRunnable(j Job) bool {
	if !j.Enabled {
		return false
	}
	if j.PausedAt != nil || j.PausedReason != nil || j.State == "paused" {
		return false
	}
	return true
}

func jobToMap(j Job) map[string]any {
	b, _ := json.Marshal(j)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

func jobFromMap(m map[string]any) Job {
	b, _ := json.Marshal(m)
	var j Job
	_ = json.Unmarshal(b, &j)
	if j.Skills == nil {
		j.Skills = []string{}
	}
	return j
}

// JobsPathUnder returns hermesHome/cron/jobs.json.
func JobsPathUnder(hermesHome string) string {
	return filepath.Join(hermesHome, "cron", jobsFileName)
}

// NowISO is formatISO for callers that stamp paused_at outside Store methods.
func NowISO(t time.Time) string { return formatISO(t.UTC()) }
