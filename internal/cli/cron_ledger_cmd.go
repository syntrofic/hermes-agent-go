package cli

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/cron"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official hermes_cli/cron.py cron_runs / cron_incidents / cron_notepad.
func init() {
	Register("cron runs", cmdCronRuns)
	Register("cron history", cmdCronRuns)
	Register("cron incidents", cmdCronIncidents)
	Register("cron notepad", cmdCronNotepad)
}

func rowStr(r cron.Row, key, def string) string {
	v, ok := r[key]
	if !ok {
		return def
	}
	return pyval.Str(v)
}

func cmdCronRuns(c *Ctx) int {
	var job *string
	if s, ok := c.Args["job_id"].(string); ok {
		job = &s
	}
	recs, err := cronStore().ListExecutions(job, intArg(c, "limit", 20))
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	if len(recs) == 0 {
		fmt.Fprintln(c.Stdout, "No cron execution attempts recorded.")
		return 0
	}
	for _, r := range recs {
		fmt.Fprintf(c.Stdout, "%s  %s  job=%s  source=%s  %s\n", rowStr(r, "id", "?"), pyLJust(rowStr(r, "status", "?"), 9),
			rowStr(r, "job_id", "?"), rowStr(r, "source", "?"), rowStr(r, "claimed_at", "?"))
		if e := r["error"]; pyTruthy(e) {
			fmt.Fprintf(c.Stdout, "    %s\n", pyval.Str(e))
		}
	}
	return 0
}

func cronBanner(c *Ctx, title string) {
	fmt.Fprintln(c.Stdout)
	rule := strings.Repeat("─", 73)
	for _, l := range []string{"┌" + rule + "┐", "│" + strings.Repeat(" ", 25) + pyLJust(title, 48) + "│", "└" + rule + "┘"} {
		fmt.Fprintln(c.Stdout, config.Color(l, config.ColorCyan))
	}
	fmt.Fprintln(c.Stdout)
}

var wsRunRE = regexp.MustCompile(`\s+`)

func cmdCronIncidents(c *Ctx) int {
	s := cronStore()
	action := strArg(c, "incident_action")
	if action == "ack" {
		id := strArg(c, "incident_id")
		if id == "" {
			fmt.Fprintln(c.Stdout, config.Color("✗ Incident ID required: hermes cron incidents ack <incident_id>", config.ColorRed))
			return 1
		}
		ok, err := s.AckIncident(id)
		if err != nil {
			fmt.Fprintf(c.Stderr, "Error: %v\n", err)
			return 1
		}
		if ok {
			fmt.Fprintln(c.Stdout, config.Color(fmt.Sprintf("✓ Incident %s acknowledged (closed).", id), config.ColorGreen))
		} else {
			fmt.Fprintln(c.Stdout, config.Color(fmt.Sprintf("Incident %s not found or already closed.", id), config.ColorYellow))
		}
		return 0
	}
	state := strArg(c, "state")
	incs, err := s.ListIncidents(state)
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	if len(incs) == 0 {
		fmt.Fprintln(c.Stdout, config.Color("No cron failure incidents recorded.", config.ColorDim))
		if state != "" {
			fmt.Fprintln(c.Stdout, config.Color(fmt.Sprintf("  (filtered by state '%s')", state), config.ColorDim))
		}
		return 0
	}
	cronBanner(c, "Cron Failure Incidents")
	stateColors := map[string]string{"detected": config.ColorRed, "alerted": config.ColorYellow, "resolved": config.ColorGreen, "closed": config.ColorDim}
	for _, inc := range incs {
		st := rowStr(inc, "state", "")
		col, ok := stateColors[st]
		if !ok {
			col = config.ColorDim
		}
		errText := ""
		if pyTruthy(inc["error"]) {
			errText = pyval.Str(inc["error"])
		}
		errText = strings.TrimSpace(wsRunRE.ReplaceAllString(errText, " "))
		if r := []rune(errText); len(r) > 160 {
			errText = strings.TrimRight(string(r[:157]), " \t\n\r\f\v") + "..."
		}
		fmt.Fprintf(c.Stdout, "  %s  %s\n", config.Color(rowStr(inc, "id", ""), config.ColorYellow), config.Color(st, col))
		rows := [][2]string{{"Job", rowStr(inc, "job_id", "")}, {"Type", rowStr(inc, "failure_type", "unknown")},
			{"First seen", rowStr(inc, "first_seen_at", "?")}, {"Last seen", rowStr(inc, "last_seen_at", "?")}, {"Error", errText}}
		for _, r := range rows {
			fmt.Fprintf(c.Stdout, "    %s%s\n", pyLJust(r[0]+":", 12), r[1])
		}
		if pyTruthy(inc["output_file"]) {
			fmt.Fprintf(c.Stdout, "    %s%s\n", pyLJust("Output:", 12), pyval.Str(inc["output_file"]))
		}
		fmt.Fprintln(c.Stdout)
	}
	fmt.Fprintln(c.Stdout, config.Color(fmt.Sprintf("  %d incident(s)  |  ack one with: hermes cron incidents ack <id>", len(incs)), config.ColorDim))
	return 0
}

func cmdCronNotepad(c *Ctx) int {
	s := cronStore()
	job := strArg(c, "job_id")
	action := strArg(c, "notepad_action")
	if action == "" {
		action = "list"
	}
	key, hasKey := c.Args["key"].(string)
	value, hasValue := c.Args["value"].(string)
	if job == "" {
		fmt.Fprintln(c.Stdout, config.Color("A job ID is required.", config.ColorRed))
		return 1
	}
	fail := func(err error) int {
		var ne *cron.NoteError
		if errors.As(err, &ne) {
			fmt.Fprintln(c.Stdout, config.Color("Notepad error: "+ne.Msg, config.ColorRed))
			return 1
		}
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	if action != "set" && action != "get" && action != "delete" {
		notes, err := s.ListNotes(job)
		if err != nil {
			return fail(err)
		}
		if len(notes) == 0 {
			fmt.Fprintln(c.Stdout, config.Color(fmt.Sprintf("Notepad for job %s is empty.", job), config.ColorDim))
		}
		for _, n := range notes {
			fmt.Fprintf(c.Stdout, "  %s = %s\n    %s\n", config.Color(rowStr(n, "key", ""), config.ColorYellow), rowStr(n, "value", ""),
				config.Color("updated: "+rowStr(n, "updated_at", ""), config.ColorDim))
		}
		return 0
	}
	usage := action + " <key>"
	if action == "set" {
		usage = "set <key> <value>"
	}
	if !hasKey || (action == "set" && !hasValue) {
		fmt.Fprintln(c.Stdout, config.Color("Usage: hermes cron notepad <job_id> "+usage, config.ColorRed))
		return 1
	}
	switch action {
	case "set":
		if err := s.SetNote(job, key, value); err != nil {
			return fail(err)
		}
		fmt.Fprintln(c.Stdout, config.Color(fmt.Sprintf("Set notepad key '%s' for job %s.", key, job), config.ColorGreen))
		return 0
	case "get":
		v, ok, err := s.GetNote(job, key)
		if err != nil {
			return fail(err)
		}
		if ok {
			fmt.Fprintln(c.Stdout, v)
			return 0
		}
	default:
		ok, err := s.DeleteNote(job, key)
		if err != nil {
			return fail(err)
		}
		if ok {
			fmt.Fprintln(c.Stdout, config.Color(fmt.Sprintf("Deleted notepad key '%s' for job %s.", key, job), config.ColorGreen))
			return 0
		}
	}
	fmt.Fprintln(c.Stdout, config.Color(fmt.Sprintf("No notepad key '%s' for job %s.", key, job), config.ColorYellow))
	return 1
}
