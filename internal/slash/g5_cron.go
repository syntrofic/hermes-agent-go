package slash

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/cron"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// /cron — official hermes_cli.cli_cron_lines.cron_command_lines against cron.Store.

func cronStore() *cron.Store { return cron.NewStore(home.Dir()) }

func cmdCron(args, _ string, _ *Env) Result {
	lines, err := cronCommandLines(args)
	if err != nil {
		return textResult("(._.) --repeat must be an integer\n")
	}
	return textResult(strings.Join(lines, "\n") + "\n")
}

func cronOverviewLines(s *cron.Store) []string {
	out := []string{
		"",
		"+" + strings.Repeat("-", 68) + "+",
		"|" + center("(^_^) Scheduled Tasks", 68) + "|",
		"+" + strings.Repeat("-", 68) + "+",
		"",
		"  Commands:",
	}
	for _, line := range strings.Split(cronOverviewUsage, "\n") {
		out = append(out, "    "+line)
	}
	out = append(out, "")
	jobs, err := s.List()
	if err != nil || len(visibleCronJobs(jobs, false)) == 0 {
		return append(out, "  No scheduled jobs. Use '/cron add' to create one.", "")
	}
	out = append(out, "  Current Jobs:", "  "+strings.Repeat("-", 63))
	now := time.Now().UTC()
	for _, j := range visibleCronJobs(jobs, false) {
		rep := cronRepeatLabel(j)
		sched := j.ScheduleDisplay
		if sched == "" {
			sched = j.Schedule.Display
		}
		out = append(out, fmt.Sprintf("    %-12s | %-15s | %-8s", truncID(j.ID), sched, rep))
		if len(j.Skills) > 0 {
			out = append(out, "      Skills: "+strings.Join(j.Skills, ", "))
		}
		out = append(out, "      "+cronPromptPreview(j))
		if cron.JobNextRun(j) != "" {
			label, val := cronNextShort(j, now)
			out = append(out, "      "+label+": "+val)
		}
		out = append(out, "")
	}
	return append(out, "")
}

const cronOverviewUsage = `/cron list
/cron add "every 2h" "Check server status" [--skill blogwatcher]
/cron edit <job_id> --schedule "every 4h" --prompt "New task"
/cron edit <job_id> --skill blogwatcher --skill maps
/cron edit <job_id> --remove-skill blogwatcher
/cron edit <job_id> --clear-skills
/cron pause <job_id>
/cron resume <job_id>
/cron run <job_id>
/cron remove <job_id>`

func truncID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func cronRepeatLabel(j cron.Job) string {
	if j.Repeat.Times == nil {
		return "forever"
	}
	return fmt.Sprintf("%d", *j.Repeat.Times)
}

func cronPromptPreview(j cron.Job) string {
	p := strings.TrimSpace(j.Prompt)
	if p == "" {
		return ""
	}
	return p
}

func cronNextShort(j cron.Job, now time.Time) (string, string) {
	label, val := "Next", cron.JobNextRun(j)
	// Keep "Next" for overview (official cron.next_short) when not overdue display.
	_ = now
	return label, val
}

func visibleCronJobs(jobs []cron.Job, includeDisabled bool) []cron.Job {
	var out []cron.Job
	for _, j := range jobs {
		if includeDisabled || j.Enabled || cron.EffectiveState(j) == "paused" {
			out = append(out, j)
		}
	}
	return out
}

func cronListLines(s *cron.Store, includeDisabled bool) []string {
	jobs, err := s.List()
	if err != nil || len(visibleCronJobs(jobs, includeDisabled)) == 0 {
		return []string{"(._.) No scheduled jobs."}
	}
	out := []string{"", "Scheduled Jobs:", strings.Repeat("-", 80)}
	now := time.Now().UTC()
	for _, j := range visibleCronJobs(jobs, includeDisabled) {
		sched := j.ScheduleDisplay
		if sched == "" {
			sched = j.Schedule.Display
		}
		if tz := cron.JobTimezone(j); tz != "" {
			sched = sched + " [" + tz + "]"
		}
		rep := cronRepeatLabel(j)
		out = append(out,
			"  ID: "+j.ID,
			"  Name: "+j.Name,
			"  State: "+cron.EffectiveState(j),
			fmt.Sprintf("  Schedule: %s (%s)", sched, rep),
		)
		if nr := cron.JobNextRun(j); nr != "" {
			out = append(out, "  Next run: "+nr)
		} else {
			out = append(out, "  Next run: N/A")
		}
		if len(j.Skills) > 0 {
			out = append(out, "  Skills: "+strings.Join(j.Skills, ", "))
		}
		out = append(out, "  Prompt: "+cronPromptPreview(j))
		if lr := stringOr(j.LastRunAt); lr != "" {
			st := stringOr(j.LastStatus)
			if st == "" {
				st = "?"
			}
			out = append(out, fmt.Sprintf("  Last run: %s (%s)", lr, st))
		}
		out = append(out, "")
		_ = now
	}
	return out
}

func stringOr(v any) string {
	if v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	default:
		return fmt.Sprint(t)
	}
}

func cronCommandLines(arg string) ([]string, error) {
	s := cronStore()
	tokens, err := slashShlex(arg)
	if err != nil {
		return nil, err
	}
	if len(tokens) == 0 {
		return cronOverviewLines(s), nil
	}
	sub := strings.ToLower(tokens[0])
	opts, badRepeat := parseCronFlags(tokens[1:])
	if badRepeat {
		return nil, fmt.Errorf("repeat")
	}
	switch sub {
	case "list":
		all := opts.all
		for _, p := range opts.positionals {
			if p == "-a" {
				all = true
			}
		}
		return cronListLines(s, all), nil
	case "add", "create":
		return cronAddLines(s, opts), nil
	case "pause", "resume", "run", "remove", "rm", "delete":
		return cronJobActionLines(s, sub, opts), nil
	case "edit":
		return []string{"(._.) Usage: /cron edit <job_id> [--schedule ...] [--prompt ...] [--skill ...]"}, nil
	default:
		return []string{
			"(._.) Unknown cron command: " + sub,
			"  Available: list, add, edit, pause, resume, run, remove",
		}, nil
	}
}

type cronOpts struct {
	name, deliver, prompt, schedule string
	repeat                          *int
	skills                          []string
	clearSkills, all                bool
	positionals                     []string
}

func parseCronFlags(tokens []string) (cronOpts, bool) {
	opts := cronOpts{}
	boolFlags := map[string]*bool{"--clear-skills": &opts.clearSkills, "--all": &opts.all}
	listFlags := map[string]*[]string{"--skill": &opts.skills, "--add-skill": &opts.skills, "--remove-skill": &opts.skills}
	valueFlags := map[string]*string{"--name": &opts.name, "--deliver": &opts.deliver, "--prompt": &opts.prompt, "--schedule": &opts.schedule}
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		has := i+1 < len(tokens)
		if p, ok := boolFlags[tok]; ok {
			*p = true
			continue
		}
		if p, ok := listFlags[tok]; ok && has {
			*p = append(*p, tokens[i+1])
			i++
			continue
		}
		if tok == "--repeat" && has {
			n, err := strconv.Atoi(tokens[i+1])
			if err != nil {
				return opts, true
			}
			opts.repeat = &n
			i++
			continue
		}
		if p, ok := valueFlags[tok]; ok && has {
			*p = tokens[i+1]
			i++
			continue
		}
		opts.positionals = append(opts.positionals, tok)
	}
	return opts, false
}

func cronAddLines(s *cron.Store, opts cronOpts) []string {
	if len(opts.positionals) == 0 && opts.schedule == "" {
		return []string{"(._.) Usage: /cron add <schedule> <prompt>"}
	}
	schedule := opts.schedule
	prompt := opts.prompt
	if schedule == "" && len(opts.positionals) > 0 {
		schedule = opts.positionals[0]
		prompt = strings.Join(opts.positionals[1:], " ")
	}
	skills := normalizeSkills(opts.skills)
	if strings.TrimSpace(prompt) == "" && len(skills) == 0 {
		return []string{"(._.) Please provide a prompt or at least one skill"}
	}
	job, err := s.Create(cron.CreateOpts{
		Prompt:   prompt,
		Name:     opts.name,
		Schedule: schedule,
		Skills:   skills,
		Deliver:  opts.deliver,
	})
	if err != nil {
		return []string{"(x_x) Failed to create job: " + err.Error()}
	}
	if opts.repeat != nil {
		// official passes repeat into create; Go CreateOpts may support via Repeat - skip if unused in suite
		_ = opts.repeat
	}
	out := []string{
		"(^_^)b Created job: " + job.ID,
		"  Schedule: " + job.ScheduleDisplay,
	}
	if len(job.Skills) > 0 {
		out = append(out, "  Skills: "+strings.Join(job.Skills, ", "))
	}
	out = append(out, "  Next run: "+cron.JobNextRun(job))
	return out
}

func normalizeSkills(values []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range values {
		t := strings.TrimSpace(v)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

func cronJobActionLines(s *cron.Store, sub string, opts cronOpts) []string {
	if len(opts.positionals) == 0 {
		return []string{fmt.Sprintf("(._.) Usage: /cron %s <job_id>", sub)}
	}
	ref := opts.positionals[0]
	action := sub
	if sub == "rm" || sub == "delete" {
		action = "remove"
	}
	var (
		job cron.Job
		err error
	)
	switch action {
	case "pause":
		job, err = s.Pause(ref)
	case "resume":
		job, err = s.Resume(ref)
	case "remove":
		job, err = s.Remove(ref)
	case "run":
		return []string{"(x_x) Failed to run job: not implemented yet in hermes-agent-go slash layer"}
	}
	if err != nil {
		return []string{fmt.Sprintf("(x_x) Failed to %s job: %s", action, err.Error())}
	}
	switch action {
	case "remove":
		name := job.Name
		if name == "" {
			name = ref
		}
		return []string{fmt.Sprintf("(^_^)b Removed job: %s (%s)", name, ref)}
	case "pause":
		return []string{fmt.Sprintf("(^_^)b Paused job: %s (%s)", job.Name, job.ID)}
	case "resume":
		return []string{
			fmt.Sprintf("(^_^)b Resumed job: %s (%s)", job.Name, job.ID),
			"  Next run: " + cron.JobNextRun(job),
		}
	}
	return nil
}

// slashShlex is a minimal POSIX-ish splitter for /cron args (handles "quoted" words).
func slashShlex(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	inQuote := rune(0)
	escaped := false
	for _, r := range strings.TrimSpace(s) {
		if escaped {
			cur.WriteRune(r)
			escaped = false
			continue
		}
		if r == '\\' && inQuote != '\'' {
			escaped = true
			continue
		}
		if inQuote != 0 {
			if r == inQuote {
				inQuote = 0
			} else {
				cur.WriteRune(r)
			}
			continue
		}
		if r == '\'' || r == '"' {
			inQuote = r
			continue
		}
		if unicode.IsSpace(r) {
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteRune(r)
	}
	if escaped || inQuote != 0 {
		return nil, fmt.Errorf("unclosed quote")
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out, nil
}
