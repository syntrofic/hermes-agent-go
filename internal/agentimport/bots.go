package agentimport

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/cron"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

func fallback(m obj, key, otherwise string) string {
	v := strings.TrimSpace(str(m[key]))
	if v == "" {
		return otherwise
	}
	return v
}
func (o Options) product() string {
	if o.Agent == "openbot" {
		return "OpenBot"
	}
	return "Grok Bot"
}

func (o Options) runBots() int {
	explicit := o.Source
	fmt.Fprintln(o.Out)
	o.banner()
	var data botData
	var warnings, redactions []string
	label := ""
	if o.Agent == "openbot" {
		root := o.openBotHome()
		if root == "" {
			extra := ""
			if explicit != "" {
				extra = " at " + explicit
			}
			fmt.Fprintln(o.Out)
			o.problem("OpenBot's data folder (with openbot.db) was not found" + extra + ".")
			o.info("Point at it: hermes import-agent openbot --source '<OpenBot user data folder>'")
			return 1
		}
		label = root
		o.Source = root
		var err error
		data, err = o.openBots()
		if err != nil {
			warnings = append(warnings, "Could not read OpenBot's database: "+err.Error())
		}
	} else {
		files, err := o.exportFiles()
		if err != nil {
			fmt.Fprintln(o.Out)
			o.problem(err.Error())
			return 1
		}
		if len(files) == 0 {
			o.printExportInstructions()
			return 0
		}
		data, warnings, redactions = o.readExports(files)
		label = strings.Join(files, ", ")
	}
	o.settings(label)
	return o.applyImport(explicit, func(execute bool) report {
		a := importer{Options: o, execute: execute}
		a.Secrets = redactions
		kind := "export"
		if o.Agent == "openbot" {
			kind = "database"
		}
		for _, warning := range warnings {
			a.record(kind, "", "error", warning)
		}
		for _, problem := range data.problems {
			a.skip("database", problem)
		}
		selected := data.bots
		if len(o.Bots) > 0 {
			selected = nil
			for _, m := range data.bots {
				if slices.ContainsFunc(o.Bots, func(name string) bool {
					return strings.EqualFold(strings.TrimSpace(name), strings.TrimSpace(str(m["name"])))
				}) {
					selected = append(selected, m)
				}
			}
			if len(selected) == 0 {
				a.skip("export", "No bot or agent matches --bot")
				return a.report
			}
		}
		if len(selected) == 0 && o.Agent == "openbot" && len(warnings) == 0 {
			a.skip("agents", "No agents in OpenBot")
		}
		claimed := map[string]string{}
		for _, m := range selected {
			a.bot(m, len(selected) == 1, claimed)
		}
		if len(data.servers) > 0 {
			a.servers(data.servers)
		}
		for _, name := range keys(data.passthrough) {
			a.skip("mcp-env-passthrough", "OpenBot passed "+strings.Join(data.passthrough[name], ", ")+" to this server from its environment; add them under mcp_servers."+name+".env (secrets in the profile's .env)")
		}
		slices.Sort(a.Secrets)
		a.Secrets = slices.Compact(a.Secrets)
		return a.report
	})
}
func (a *importer) bot(m obj, single bool, claimed map[string]string) {
	name := strings.TrimSpace(str(m["name"]))
	a.role(name, m, single)
	for _, pair := range [][3]string{{"memories", "memories", "MEMORY.md"}, {"user_facts", "user-facts", "USER.md"}} {
		var values []string
		for _, s := range texts(m[pair[0]]) {
			if s = strings.TrimSpace(s); s != "" {
				values = append(values, s)
			}
		}
		if len(values) == 0 {
			a.skip(pair[1], "No "+strings.ReplaceAll(pair[1], "-", " ")+" found")
		} else {
			a.mergeMemory(pair[1], pair[2], values)
		}
	}
	skills := a.botSkills(dicts(m["skills"]), claimed)
	a.routines(name, dicts(m["routines"]), skills)
	servers := obj{}
	var others []string
	for _, app := range dicts(m["apps"]) {
		label := strings.TrimSpace(str(app["name"]))
		url := strings.TrimSpace(str(app["mcp_url"]))
		if strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://") {
			servers[slug(label)] = obj{"url": url}
		} else if label != "" {
			others = append(others, label)
		}
	}
	if len(servers) > 0 {
		a.servers(servers)
	}
	if len(others) > 0 {
		a.skip("apps", "Connect these in Hermes yourself (their logins stay in "+a.product()+"): "+strings.Join(others, ", "))
	}
	if shared := sub(m, "mcp_servers"); len(shared) > 0 {
		a.servers(shared)
	}
}
func (a *importer) role(name string, m obj, single bool) {
	instructions := strings.TrimSpace(str(m["instructions"]))
	if instructions == "" {
		a.skip("role", "No instructions found")
		return
	}
	dest := filepath.Join(a.Home, "SOUL.md")
	b, e := read(dest)
	if e != nil && !os.IsNotExist(e) {
		a.record("role", dest, "error", e.Error())
		return
	}
	current := strings.TrimSpace(string(b))
	if strings.Contains(current, instructions) {
		a.skip("role", "Already in SOUL.md")
		return
	}
	if single && (current == "" || current == strings.TrimSpace(home.DefaultSoulMD()) || a.Overwrite) {
		title := "# " + name
		if v := strings.TrimSpace(str(m["title"])); v != "" {
			title += " — " + v
		}
		a.apply("role", dest, func() error {
			if current != "" {
				if e := write(a.Home, "SOUL.md.bak."+a.Agent, b); e != nil {
					return e
				}
			}
			return write(a.Home, "SOUL.md", []byte(title+"\n\n"+instructions+"\n"))
		})
		return
	}
	lines := entries(instructions)
	for i, s := range lines {
		lines[i] = a.product() + " " + name + ": " + s
	}
	a.mergeMemory("role", "MEMORY.md", lines)
}

var skillNameField = regexp.MustCompile(`(?m)\A(---\s*\n(?:.*\n)*?)name:[^\n]*\n`)

func (a *importer) botSkills(skills []obj, claimed map[string]string) map[string]string {
	mapped := map[string]string{}
	if len(skills) == 0 {
		a.skip("skills", "No skills found")
		return mapped
	}
	for _, skill := range skills {
		label := strings.TrimSpace(str(skill["name"]))
		body := strings.TrimSpace(str(skill["instructions"]))
		folder := ""
		// Only workspace paths located by the read-only OpenBot adapter are trusted.
		if a.Agent == "openbot" {
			folder = str(skill["path"])
		}
		if label == "" || folder == "" && body == "" {
			a.skip("skill", "Skill has no name or no instructions")
			continue
		}
		identity := strings.ToLower(label) + "\x00" + folder + body
		key := slug(label)
		for i := 2; claimed[key] != "" && claimed[key] != identity; i++ {
			key = fmt.Sprintf("%s-%d", slug(label), i)
		}
		claimed[key] = identity
		rel := filepath.Join("skills", a.Agent+"-imports", key)
		dest, e := target(a.Home, rel)
		if e != nil {
			a.record("skill", "", "error", e.Error())
			continue
		}
		mapped[strings.ToLower(label)] = key
		if dir(dest) && !a.Overwrite {
			a.record("skill", dest, "conflict", "Destination skill already exists")
			continue
		}
		a.apply("skill", dest, func() error {
			if folder != "" {
				if e := installSkill(folder, dest); e != nil {
					return e
				}
				raw, e := read(filepath.Join(dest, "SKILL.md"))
				if e != nil {
					return e
				}
				raw = skillNameField.ReplaceAll(raw, []byte("${1}name: "+key+"\n"))
				return write(a.Home, filepath.Join(rel, "SKILL.md"), raw)
			}
			desc := []rune(strings.Join(strings.Fields(fallback(skill, "description", "Imported Grok Bot skill: "+label)), " "))
			rendered, _ := json.Marshal(string(desc[:min(300, len(desc))]))
			if !strings.HasPrefix(body, "# ") {
				body = "# " + label + "\n\n" + body
			}
			return write(a.Home, filepath.Join(rel, "SKILL.md"), []byte(fmt.Sprintf("---\nname: %s\ndescription: %s\n---\n\n%s\n", key, rendered, body)))
		})
	}
	return mapped
}

func (o Options) deliver() string {
	defaults := map[string]string{}
	if raw, e := read(filepath.Join(o.Home, ".env")); e == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
			if strings.HasSuffix(k, "_HOME_CHANNEL") {
				defaults[k] = strings.Trim(strings.TrimSpace(v), "'\"")
			}
		}
	}
	for _, platform := range strings.Fields("telegram discord slack whatsapp signal matrix qqbot feishu dingtalk mattermost") {
		key := strings.ToUpper(platform) + "_HOME_CHANNEL"
		if defaults[key] != "" || o.Home == home.Dir() && strings.TrimSpace(os.Getenv(key)) != "" {
			return platform
		}
	}
	cfg, _ := configMap(o.Home)
	platforms := sub(cfg, "platforms")
	for _, name := range keys(platforms) {
		if v := sub(platforms, name)["home_channel"]; v != nil && v != "" {
			return strings.ToLower(name)
		}
	}
	return "local"
}

type jobReceipt struct {
	ID, Where, Deliver string
	Paused             bool
}

func (a *importer) routines(name string, routines []obj, skills map[string]string) {
	if len(routines) == 0 {
		a.skip("routines", "No routines found")
		return
	}
	if _, err := target(a.Home, "cron/jobs.json"); err != nil {
		a.record("routine", "", "error", err.Error())
		return
	}
	store := cron.NewStore(a.Home)
	existing, planned := map[string]bool{}, map[string]bool{}
	if regular(store.JobsPath()) {
		raw, e := read(store.JobsPath())
		var jobs cron.File
		if e != nil || json.Unmarshal(raw, &jobs) != nil {
			a.record("routine", "", "error", "Could not read existing cron jobs")
			return
		}
		for _, j := range jobs.Jobs {
			existing[j.Name] = true
		}
	}
	deliver := a.deliver()
	var events, needs []obj
	var rendered []string
	for _, r := range routines {
		label := fallback(r, "name", "routine")
		jobName := name + ": " + label
		for n := 2; planned[jobName] && !existing[jobName]; n++ {
			jobName = fmt.Sprintf("%s: %s (%d)", name, label, n)
		}
		instruction := strings.TrimSpace(str(r["instruction"]))
		if instruction == "" {
			a.skip("routine", "Routine has no instruction")
			continue
		}
		trigger := strings.ToLower(fallback(r, "trigger", "schedule"))
		switch trigger {
		case "schedule", "scheduled", "time", "cron", "interval":
		default:
			events = append(events, r)
			continue
		}
		zone := str(r["timezone"])
		loc, e := time.LoadLocation(zone)
		if e != nil {
			zone = ""
			loc = time.UTC
		}
		schedule := ""
		for _, key := range []string{"schedule_cron", "schedule_text"} {
			text := strings.TrimSpace(str(r[key]))
			if text == "" {
				continue
			}
			if _, e := cron.ParseSchedule(text, time.Now(), loc); e == nil {
				schedule = text
				break
			}
		}
		if schedule == "" {
			needs = append(needs, r)
			continue
		}
		if existing[jobName] {
			a.skip("routine", "A cron job with this name already exists (imported before?)")
			continue
		}
		planned[jobName] = true
		var mapped []string
		for _, s := range texts(r["skills"]) {
			if k := skills[strings.ToLower(s)]; k != "" {
				mapped = append(mapped, k)
			}
		}
		paused := !a.ActivateRoutines || r["paused"] == true
		opts := cron.CreateOpts{Name: jobName, Prompt: instruction, Schedule: schedule, Skills: mapped, Paused: paused, Timezone: zone, Location: loc, Deliver: deliver}
		if paused {
			opts.PausedReason = "Imported from " + a.product() + ": resume once the " + a.product() + " routine is off"
		}
		where := fmt.Sprintf("cron job '%s' (delivers to %s)", jobName, deliver)
		id := ""
		if a.execute {
			job, e := store.Create(opts)
			if e != nil {
				a.record("routine", where, "error", e.Error())
				continue
			}
			id = job.ID
			a.Jobs = append(a.Jobs, jobReceipt{id, where, deliver, paused})
		}
		a.record("routine", where, "imported", "")
		desc := "'" + jobName + "'"
		if id != "" {
			desc += " (id " + id + ")"
		}
		if paused {
			desc += " [paused]"
		}
		rendered = append(rendered, desc)
	}
	notes := ""
	if len(events)+len(needs) > 0 {
		notes = a.routineNotes(name, events, needs)
	}
	if len(rendered) > 0 {
		extra := ""
		if notes != "" {
			extra = " Routines the import could not turn into jobs are in " + notes + "."
		}
		msg := fmt.Sprintf("Imported from %s on %s: Bot '%s' routines became Hermes cron jobs: %s.%s Do not recreate these routines — they already exist as cron jobs; resume or edit them instead.", a.product(), time.Now().Format("2006-01-02"), name, strings.Join(rendered, ", "), extra)
		a.mergeMemory("import-record", "MEMORY.md", []string{msg})
	}
}
func (a *importer) routineNotes(name string, events, needs []obj) string {
	rel := filepath.Join(a.Agent+"-import", slug(name)+"-event-routines.md")
	path, e := target(a.Home, rel)
	if e != nil {
		a.record("event-routines", "", "error", e.Error())
		return ""
	}
	var lines []string
	if len(events) > 0 {
		lines = append(lines, "# "+name+": "+a.product()+" routines that run on an event", "", "These start on something happening instead of a schedule, so they were not turned into cron jobs. Recreate each in Hermes (ask Hermes to set it up from this file).", "")
		for _, r := range events {
			lines = append(lines, "## "+fallback(r, "name", "routine"), "", "- Trigger: "+fallback(r, "trigger", "unknown"), "- Details: "+fallback(r, "trigger_details", fallback(r, "schedule_text", "n/a")), "", strings.TrimSpace(str(r["instruction"])), "")
		}
	}
	var names []string
	if len(needs) > 0 {
		lines = append(lines, "# Routines that need a schedule", "", "These ARE scheduled routines, but their time is only in words Hermes cron could not parse. Give each a schedule (ask Hermes to create the cron job from this file).", "")
		for _, r := range needs {
			label := fallback(r, "name", "routine")
			names = append(names, label)
			lines = append(lines, "## "+label, "", "- Schedule (unparsed): "+fallback(r, "schedule_text", fallback(r, "schedule_cron", "n/a")), "", strings.TrimSpace(str(r["instruction"])), "")
		}
	}
	text := strings.Join(lines, "\n")
	if old, e := read(path); e == nil && string(old) == text {
		a.skip("event-routines", "Notes already saved")
	} else if e == nil && !a.Overwrite {
		a.record("event-routines", path, "conflict", "Notes file exists and was edited")
	} else {
		a.apply("event-routines", path, func() error { return write(a.Home, rel, []byte(text)) })
	}
	if len(needs) > 0 {
		a.skip("needs-schedule", fmt.Sprintf("%d routine(s) need a schedule set: %s", len(needs), strings.Join(names, ", ")))
	}
	return path
}

func (o Options) reportJobs(jobs []jobReceipt) {
	paused := 0
	for _, j := range jobs {
		if j.Paused {
			paused++
		}
	}
	selector := ""
	if home.IsProfileShaped(o.Home) {
		selector = "-p " + filepath.Base(o.Home) + " "
	}
	if paused > 0 {
		fmt.Fprintln(o.Out)
		o.info(fmt.Sprintf("%d routine(s) were created PAUSED so they don't run twice. Once you turn the routine off in %s, resume its copy here:", paused, o.product()))
		for _, j := range jobs {
			if j.Paused {
				o.info("  hermes " + selector + "cron resume " + j.ID + "    # " + j.Where)
			}
		}
	}
	for _, j := range jobs {
		if j.Deliver == "local" {
			o.info(fmt.Sprintf("  %s: results land in %s/ — to have them sent somewhere: hermes cron edit %s --deliver <platform>", j.Where, filepath.Join(o.Home, "cron", "output", j.ID), j.ID))
		} else {
			o.info("  " + j.Where + ": results are delivered to " + j.Deliver + ".")
		}
	}
}
