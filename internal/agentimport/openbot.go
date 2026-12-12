package agentimport

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

func (o Options) openBotHome() string {
	paths := []string{o.Source}
	if o.Source == "" {
		paths = nil
		for _, rel := range []string{"Library/Application Support/OpenBot", ".config/OpenBot", "AppData/Roaming/OpenBot"} {
			paths = append(paths, filepath.Join(o.UserHome, rel))
		}
	}
	for _, p := range paths {
		if filepath.Base(p) == "openbot.db" && regular(p) {
			p = filepath.Dir(p)
		}
		if regular(filepath.Join(p, "openbot.db")) {
			abs, _ := filepath.Abs(p)
			return abs
		}
	}
	return ""
}

func intValue(v any) int {
	n, e := strconv.Atoi(fmt.Sprint(v))
	if e != nil {
		return -1
	}
	return n
}
func numbers(v any) string {
	vals, _ := v.([]any)
	var out []string
	for _, x := range vals {
		out = append(out, strconv.Itoa(intValue(x)))
	}
	return strings.Join(out, ",")
}
func clockFields(input string) string {
	h, m, ok := strings.Cut(input, ":")
	if !ok || intValue(h) < 0 || intValue(m) < 0 {
		return ""
	}
	return fmt.Sprintf("%d %d", intValue(m), intValue(h))
}

var bareStep = regexp.MustCompile(`^\d+/\d+$`)

func openBotSchedule(s obj, zone string) string {
	clock := clockFields(str(s["time"]))
	switch str(s["kind"]) {
	case "hourly":
		if m := intValue(s["minute"]); m >= 0 {
			return fmt.Sprintf("%d * * * *", m)
		}
	case "daily", "weekdays", "weekly", "monthly":
		if clock == "" {
			return ""
		}
		switch str(s["kind"]) {
		case "daily":
			return clock + " * * *"
		case "weekdays":
			return clock + " * * 1-5"
		case "weekly":
			if day := intValue(s["weekday"]); day >= 0 {
				return fmt.Sprintf("%s * * %d", clock, day)
			}
		case "monthly":
			if day := intValue(s["day"]); day >= 0 {
				return fmt.Sprintf("%s %d * *", clock, day)
			}
		}
	case "interval":
		n := intValue(s["amount"])
		unit := str(s["unit"])
		anchor, e := time.Parse(time.RFC3339, str(s["anchorAt"]))
		if n <= 0 || unit == "" || e != nil {
			return ""
		}
		anchor = anchor.UTC()
		if unit == "minutes" && 60%n == 0 {
			if n == 1 {
				return "* * * * *"
			}
			return fmt.Sprintf("%d-59/%d * * * *", anchor.Minute()%n, n)
		}
		if unit == "hours" && 24%n == 0 {
			return fmt.Sprintf("%d %d-23/%d * * *", anchor.Minute(), anchor.Hour()%n, n)
		}
		if unit == "days" && n == 1 {
			return fmt.Sprintf("%d %d * * *", anchor.Minute(), anchor.Hour())
		}
		return fmt.Sprintf("every %d%c", n, unit[0])
	case "custom":
		expr := strings.TrimSpace(str(s["expression"]))
		for _, f := range strings.Fields(expr) {
			if bareStep.MatchString(f) {
				return ""
			}
		}
		return expr
	case "once":
		loc, e := time.LoadLocation(zone)
		if e != nil {
			loc = time.UTC
		}
		for _, layout := range []string{"2006-01-02T15:04", "2006-01-02T15:04:05"} {
			if at, e := time.ParseInLocation(layout, str(s["date"])+"T"+str(s["time"]), loc); e == nil {
				return at.Format("2006-01-02T15:04:05-07:00")
			}
		}
	case "advanced":
		months := numbers(s["months"])
		if months == "1,2,3,4,5,6,7,8,9,10,11,12" {
			months = "*"
		}
		day, tm := sub(s, "days"), sub(s, "time")
		dom, dow := "*", "*"
		switch str(day["kind"]) {
		case "days-of-week":
			dow = numbers(day["days"])
		case "days-of-month":
			dom = numbers(day["days"])
		case "every-day":
		default:
			return ""
		}
		if tm["kind"] == "at-time" {
			clock = clockFields(str(tm["time"]))
		} else if tm["unit"] == "minutes" {
			clock = fmt.Sprintf("*/%d *", intValue(tm["amount"]))
		} else {
			clock = fmt.Sprintf("0 */%d", intValue(tm["amount"]))
		}
		if clock != "" && months != "" && dom != "" && dow != "" {
			return strings.Join([]string{clock, dom, months, dow}, " ")
		}
	}
	return ""
}

func openRows(tx *sql.Tx, query string, args ...any) []obj {
	rows, err := tx.Query(query, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil
	}
	var data []obj
	for rows.Next() {
		vals, refs := make([]any, len(cols)), make([]any, len(cols))
		for i := range vals {
			refs[i] = &vals[i]
		}
		if err := rows.Scan(refs...); err != nil {
			return data
		}
		m := obj{}
		for i, k := range cols {
			v := vals[i]
			if b, ok := v.([]byte); ok {
				v = string(b)
			}
			m[k] = v
		}
		data = append(data, m)
	}
	return data
}
func decoded(v any) any { var out any; _ = json.Unmarshal([]byte(str(v)), &out); return out }
func pairs(v any) obj {
	m := obj{}
	arr, _ := decoded(v).([]any)
	for _, entry := range arr {
		node, _ := entry.(obj)
		if k := str(node["key"]); k != "" {
			m[k] = str(node["value"])
		}
	}
	return m
}
func (o Options) workspaceSkills(workspace string) []any {
	var skills []any
	seen := map[string]bool{}
	for _, category := range strings.Fields(".agents .claude .opencode .gemini .cursor .cline .clinerules") {
		root, e := target(workspace, category+"/skills")
		if e != nil {
			continue
		}
		for _, folder := range skillDirs(root, false) {
			name := filepath.Base(folder)
			if seen[name] || regular(filepath.Join(folder, ".openbot-managed.json")) {
				continue
			}
			skills = append(skills, obj{"name": name, "path": folder})
			seen[name] = true
		}
	}
	return skills
}
func openRoutine(m obj) obj {
	s, _ := decoded(m["schedule_json"]).(obj)
	zone := str(m["timezone"])
	if zone == "" {
		zone = "UTC"
	}
	schedule := openBotSchedule(s, zone)
	if s["kind"] == "interval" {
		zone = "UTC"
	}
	trigger, detail := "schedule", ""
	if schedule == "" {
		trigger = "other"
		if s == nil {
			detail = "No schedule: run by hand, a script or a webhook in OpenBot"
		} else {
			detail = "OpenBot schedule " + str(m["schedule_json"])
		}
	}
	return obj{"name": m["name"], "instruction": m["instruction"], "timezone": zone, "paused": intValue(m["active"]) == 0, "trigger": trigger, "schedule_cron": schedule, "trigger_details": detail}
}

type botData struct {
	bots        []obj
	servers     obj
	problems    []string
	passthrough map[string][]string
}

// A read-only transaction captures one committed OpenBot generation, including
// any WAL frames, and never runs SQL supplied in the imported settings.
func (o Options) openBots() (botData, error) {
	data := botData{servers: obj{}, passthrough: map[string][]string{}}
	p := filepath.Join(o.Source, "openbot.db")
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(p), RawQuery: "mode=ro"}
	db, e := sql.Open("sqlite", uri.String())
	if e != nil {
		return data, e
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.Exec("PRAGMA trusted_schema=OFF; PRAGMA query_only=ON; PRAGMA busy_timeout=1000"); e != nil {
		return data, e
	}
	tx, e := db.Begin()
	if e != nil {
		return data, e
	}
	defer tx.Rollback()
	if len(openRows(tx, "SELECT 1 FROM sqlite_master WHERE type='table' AND name='projection_agents'")) == 0 {
		return data, errors.New("no agents table: not an OpenBot database, or a version this importer does not know (update the plugin: hermes plugins update agent-importers)")
	}
	for _, row := range openRows(tx, "SELECT * FROM projection_agents ORDER BY sort_order") {
		id := str(row["agent_id"])
		agent, ok := decoded(row["agent_json"]).(obj)
		if !ok {
			data.problems = append(data.problems, "agent "+id+": unreadable settings, skipped")
			continue
		}
		name := str(agent["name"])
		if name == "" {
			name = id
		}
		workspace := str(agent["workspacePath"])
		if workspace == "" && id != "" && filepath.Base(id) == id && id != ".." {
			workspace = filepath.Join(o.UserHome, "OpenBot", "Agents", id)
		}
		var skills, memories, routines []any
		if filepath.IsAbs(workspace) {
			// Do not let a foreign DB point the reader at an arbitrary directory.
			for _, base := range []string{o.UserHome, o.Source} {
				rel, e := filepath.Rel(base, workspace)
				if e == nil && filepath.IsLocal(rel) && rel != "." {
					if _, e := target(base, rel); e == nil {
						skills = o.workspaceSkills(workspace)
					}
					break
				}
			}
		}
		for _, r := range openRows(tx, "SELECT text FROM projection_agent_memories WHERE agent_id=? ORDER BY created_at", id) {
			if s := str(r["text"]); s != "" {
				memories = append(memories, s)
			}
		}
		for _, r := range openRows(tx, "SELECT r.*,t.schedule_json FROM projection_agent_routines r LEFT JOIN projection_routine_triggers t ON t.routine_id=r.routine_id WHERE r.agent_id=? ORDER BY r.created_at", id) {
			routines = append(routines, openRoutine(r))
		}
		data.bots = append(data.bots, obj{"name": name, "title": agent["title"], "instructions": agent["description"], "memories": memories, "skills": skills, "routines": routines})
	}
	for _, row := range openRows(tx, "SELECT * FROM projection_mcp_servers WHERE enabled=1 ORDER BY position") {
		name := strings.TrimSpace(str(row["name"]))
		if name == "" {
			continue
		}
		var srv obj
		if row["transport"] == "http" {
			srv = obj{"url": row["url"], "headers": pairs(row["headers_json"])}
		} else {
			srv = obj{"command": row["command"], "args": decoded(row["args_json"]), "env": pairs(row["env_json"]), "cwd": row["working_directory"]}
		}
		if str(srv["command"]) == "" && str(srv["url"]) == "" {
			data.problems = append(data.problems, "MCP server '"+name+"' has no command or URL")
			continue
		}
		data.servers[name] = srv
		if names := texts(decoded(row["env_passthrough_json"])); len(names) > 0 {
			data.passthrough[name] = names
		}
	}
	return data, nil
}
