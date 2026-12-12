package cron

import (
	"bytes"
	"encoding/json"
)

// knownJobKeys are Job JSON field names. Anything else is preserved in Extra.
var knownJobKeys = map[string]struct{}{
	"id": {}, "name": {}, "prompt": {}, "skills": {}, "skill": {},
	"model": {}, "provider": {}, "base_url": {}, "script": {}, "no_agent": {},
	"monitor_script": {}, "monitor_url": {}, "monitor_state": {},
	"schedule": {}, "schedule_display": {}, "repeat": {},
	"enabled": {}, "state": {}, "paused_at": {}, "paused_reason": {},
	"created_at": {}, "next_run_at": {}, "last_run_at": {}, "last_status": {},
	"last_error": {}, "deliver": {}, "origin": {}, "workdir": {},
	"timezone": {}, "grace_minutes": {},
	"fire_claim": {}, "run_claim": {}, "manual_run_at": {},
	"manual_run_restore_at": {}, "manual_run_prompt": {},
	"canonical_completions": {},
}

func unmarshalJob(data []byte, j *Job) error {
	type alias Job
	var a alias
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&a); err != nil {
		return err
	}
	*j = Job(a)
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil {
		return err
	}
	extra := map[string]json.RawMessage{}
	for k, v := range all {
		if _, known := knownJobKeys[k]; !known {
			extra[k] = v
		}
	}
	if len(extra) > 0 {
		j.Extra = extra
	}
	return nil
}

func marshalJob(j Job) ([]byte, error) {
	type alias Job
	base := alias(j)
	b, err := json.Marshal(base)
	if err != nil {
		return nil, err
	}
	if len(j.Extra) == 0 {
		return b, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	for k, v := range j.Extra {
		if _, known := knownJobKeys[k]; known {
			continue
		}
		if _, exists := m[k]; !exists {
			m[k] = v
		}
	}
	return json.Marshal(m)
}

// Record returns all persisted fields, including extension settings.
func (j Job) Record() (map[string]any, error) {
	raw, err := marshalJob(j)
	if err != nil {
		return nil, err
	}
	var result map[string]any
	err = json.Unmarshal(raw, &result)
	return result, err
}
