package store

import "database/sql"

// ListCronRuns combines the pre-runtime timestamp IDs and runtime sessions
// admitted by the scheduler. Both lookups are restricted to this job's prefix.
func (db *DB) ListCronRuns(job string, limit int) ([]map[string]any, error) {
	lo := "cron:" + job + ":"
	legacy := "cron_" + job + "_"
	rows, e := db.SQL.Query(`WITH admitted AS (
 SELECT target_session_id AS sid,substr(request_id,length(:lo)+1) AS exec_id
 FROM session_admissions
 WHERE principal_id='cron-owner' AND request_id>=:lo AND request_id<:hi
 AND ((instr(substr(request_id,6),':')=length(:lo)-5 AND instr(substr(request_id,length(:lo)+1),':')=0)
 OR (SELECT CASE WHEN json_valid(r) THEN json_extract(r,'$.cron_job.id') END
 FROM (SELECT CASE WHEN json_valid(value) THEN json_extract(value,'$.policy.request_json') END AS r
 FROM state_meta WHERE key='gateway.local_policy.v1:'||target_session_id))=:job)
 )
 SELECT s.*, COALESCE(sp.prompt,s.system_prompt) AS _prompt,
 (SELECT exec_id FROM admitted WHERE sid=s.id LIMIT 1) AS cron_execution_id,
 COALESCE((SELECT MAX(ts) FROM (
 SELECT s.last_activity_at AS ts UNION ALL SELECT MAX(m.timestamp) FROM messages m
 WHERE m.session_id=s.id AND m.timestamp BETWEEN 0 AND 4200000000.0
 ) WHERE ts BETWEEN 0 AND 4200000000.0),s.started_at) AS last_active,
 (SELECT substr(ltrim(m.content),1,63) FROM messages m WHERE m.session_id=s.id AND m.role='user'
 AND m.content IS NOT NULL AND coalesce(m.display_kind,'')<>'hidden' ORDER BY m.timestamp,m.id LIMIT 1) AS _preview_raw
 FROM sessions s LEFT JOIN system_prompts sp ON sp.hash=s.system_prompt_hash
 WHERE s.source='cron' AND s.id IN (
 SELECT id FROM sessions WHERE source='cron' AND id>=:legacy AND id<:end
 AND substr(id,length(:legacy)+1) GLOB '[0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]_[0-9][0-9][0-9][0-9][0-9][0-9]'
 UNION ALL SELECT sid FROM admitted)
 ORDER BY s.started_at DESC,s.id DESC LIMIT :lim`, sql.Named("lo", lo), sql.Named("hi", "cron:"+job+";"), sql.Named("legacy", legacy), sql.Named("end", "cron_"+job+"\x60"), sql.Named("job", job), sql.Named("lim", limit))
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	names, e := rows.Columns()
	if e != nil {
		return nil, e
	}
	out := []map[string]any{}
	for rows.Next() {
		raw := make([]any, len(names))
		ptrs := make([]any, len(names))
		for i := range raw {
			ptrs[i] = &raw[i]
		}
		if e = rows.Scan(ptrs...); e != nil {
			return nil, e
		}
		m := map[string]any{}
		for i, k := range names {
			m[k] = sqlValue(raw[i])
		}
		row := projectDashboardRow(m, true)
		row["system_prompt"] = m["_prompt"]
		row["archived"] = asTruthy(m["archived"])
		row["cron_execution_id"] = m["cron_execution_id"]
		row["cron_job_id"] = job
		out = append(out, row)
	}
	return out, rows.Err()
}
