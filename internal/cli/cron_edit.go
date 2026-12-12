package cli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/cron"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() { Register("cron edit", cmdCronEdit) }

func cmdCronEdit(c *Ctx) int {
	ref := strArg(c, "job_id")
	s := cronStore()
	fields := map[string]any{}
	for _, k := range []string{"name", "schedule", "prompt", "deliver", "failure_deliver", "model", "pinned", "workdir", "no_agent", "continuity", "script", "monitor_script", "monitor_url", "timezone", "grace_minutes", "reasoning_effort", "interpreter", "catch_up", "wrap_response"} {
		if x := c.Args[k]; x != nil {
			fields[k] = x
		}
	}
	if strings.TrimSpace(strArg(c, "name")) == "" {
		delete(fields, "name")
	}
	if c.Args["model_provider"] != nil {
		fields["provider"] = strArg(c, "model_provider")
	}
	if n, ok := intPtrArg(c, "repeat"); ok {
		fields["repeat"] = *n
	}
	if flag, ok := fields["catch_up"].(string); ok {
		fields["catch_up"] = flag == "on"
	}
	o := cron.EditOptions{Fields: fields, ReplaceSkills: stringListArg(c, "skills"), AddSkills: stringListArg(c, "add_skills"), RemoveSkills: stringListArg(c, "remove_skills"), ClearSkills: boolArg(c, "clear_skills")}
	if skill := strings.TrimSpace(strArg(c, "skill")); skill != "" {
		o.ReplaceSkills = append([]string{skill}, o.ReplaceSkills...)
	}
	if fields["pinned"] == true {
		o.MainModel, o.MainProvider = readConfigModel(s.Home)
	}
	j, err := s.Edit(ref, o)
	if err != nil {
		msg := err.Error()
		switch {
		case strings.HasPrefix(msg, "Job name '") && strings.Contains(msg, " is ambiguous"):
			fmt.Fprintln(c.Stdout, config.Color(msg, config.ColorRed))
			rows, _ := s.LoadJobsRaw()
			for _, m := range rows {
				if name, _ := m["name"].(string); strings.EqualFold(name, ref) {
					fmt.Fprintf(c.Stdout, "  %s  (name: %s)\n", m["id"], pyval.Repr(name))
				}
			}
			return 1
		case !strings.HasPrefix(msg, "Job not found: "):
			msg = "Failed to update job: " + msg
		}
		fmt.Fprintln(c.Stdout, config.Color(msg, config.ColorRed))
		return 1
	}
	fmt.Fprintln(c.Stdout, config.Color("Updated job: "+pyval.Str(j["id"]), config.ColorGreen))
	schedule, _ := j["schedule_display"].(string)
	if schedule == "" {
		if orig, ok := j["schedule"].(map[string]any); ok {
			schedule, _ = orig["display"].(string)
		}
		if schedule == "" {
			schedule = "?"
		}
	}
	fmt.Fprintf(c.Stdout, "  Name: %s\n  Schedule: %s\n", j["name"], schedule)
	skills, _ := j["skills"].([]string)
	text := "none"
	if len(skills) > 0 {
		text = strings.Join(skills, ", ")
	}
	fmt.Fprintln(c.Stdout, "  Skills: "+text)
	if j["script"] != nil {
		fmt.Fprintf(c.Stdout, "  Script: %s\n", j["script"])
	}
	for _, k := range []string{"monitor_script", "monitor_url"} {
		if j[k] != nil {
			fmt.Fprintf(c.Stdout, "  Monitor: %s (agent runs only on output change)\n", j[k])
		}
	}
	if j["no_agent"] == true {
		fmt.Fprintln(c.Stdout, "  Mode: no-agent (script stdout delivered directly)")
	}
	refs, _ := j["context_from"].([]string)
	if slices.Contains(refs, "self") {
		fmt.Fprintln(c.Stdout, "  Continuity: on (each run sees the previous run's output)")
	}
	if j["timezone"] != nil {
		fmt.Fprintf(c.Stdout, "  Timezone: %s (schedule runs on this zone's wall clock)\n", j["timezone"])
	}
	if j["workdir"] != nil {
		fmt.Fprintf(c.Stdout, "  Workdir: %s\n", j["workdir"])
	}
	if j["interpreter"] != nil {
		fmt.Fprintf(c.Stdout, "  Python: %s\n", j["interpreter"])
	}
	return 0
}
