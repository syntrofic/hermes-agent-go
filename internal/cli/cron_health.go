package cli

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/cron"
	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() {
	Register("cron doctor", cmdCronDoctor)
	Register("cron status", cmdCronStatus)
}

func cmdCronDoctor(c *Ctx) int {
	s := cronStore()
	jobs, err := s.ActiveRecords()
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	count, affected := 0, 0
	var b strings.Builder
	for _, job := range jobs {
		issues := s.DoctorIssues(job)
		if len(issues) == 0 {
			continue
		}
		count += len(issues)
		affected++
		fmt.Fprintf(&b, "  %s %s\n", config.Color(pyval.Str(job["id"]), config.ColorYellow), job["name"])
		for _, issue := range issues {
			fmt.Fprintf(&b, "    - %s\n", issue)
		}
	}
	if count == 0 {
		fmt.Fprintln(c.Stdout, config.Color("✓ Cron doctor found no issues", config.ColorGreen))
		note := "  No active jobs configured."
		if len(jobs) > 0 {
			note = fmt.Sprintf("  Checked %d active job(s).", len(jobs))
		}
		fmt.Fprintln(c.Stdout, config.Color(note, config.ColorDim))
		return 0
	}
	fmt.Fprintln(c.Stdout, config.Color(fmt.Sprintf("Cron doctor found %d issue(s) across %d job(s):", count, affected), config.ColorYellow))
	fmt.Fprintf(c.Stdout, "\n%s\n", b.String())
	fmt.Fprintln(c.Stdout, config.Color("Review the findings above, then run `hermes cron doctor` again.", config.ColorDim))
	return 1
}

const tickerFreshSeconds = 3*60 + 20

var staleTickerRE = regexp.MustCompile(`stale code: booted on (\S+), disk is at (\S+)\)`)

func cronServedByMultiplexer(profile string) bool {
	if profile == "default" || profile == "custom" || !liveDefaultMultiplexer() {
		return false
	}
	v, _ := readJSONFile(filepath.Join(home.DefaultRoot(), "gateway_state.json")).(*pyval.Map)
	if v == nil {
		return false
	}
	profiles, _ := v.M["served_profiles"].([]any)
	for _, p := range profiles {
		if p == profile {
			return true
		}
	}
	return false
}

func cmdCronStatus(c *Ctx) int {
	s := cronStore()
	jobs, err := s.ActiveRecords()
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	out := c.Stdout
	fmt.Fprintln(out)
	profile := cron.ActiveProfileName(s.Home)
	h := s.TickerHealth()
	snap := gateway.ProbeHome(s.Home)
	restart := "hermes gateway restart"
	switch {
	case snap.Running:
		printTickerHealth(c, h, snap.PIDs, restart)
	case cronServedByMultiplexer(profile):
		fmt.Fprintln(out, "  Scheduler host: the host gateway (multiplexing this profile)")
		printTickerHealth(c, h, nil, "hermes --profile default gateway restart")
	case h.Heartbeat >= 0 && h.Heartbeat <= tickerFreshSeconds && proc.PidExists(h.Writer) && !proc.IsZombie(h.Writer):
		fmt.Fprintf(out, "  Scheduler host: an in-process ticker (hermes serve / Desktop backend) ticking profile '%s'\n", profile)
		printTickerHealth(c, h, nil, "restart the Hermes Desktop app (or its serve backend)")
	default:
		fmt.Fprintln(out, config.Color(fmt.Sprintf("✗ No scheduler is serving profile '%s' — its cron jobs will NOT fire", profile), config.ColorRed))
		if h.Heartbeat > tickerFreshSeconds {
			fmt.Fprintln(out, config.Color(fmt.Sprintf("  Scheduler last ticked %s ago — jobs that came due since then have not fired.", cron.FormatLateness(h.Heartbeat)), config.ColorYellow))
		}
		fmt.Fprintln(out, "\n  Start the ONE host gateway (it multiplexes every profile, this one included):\n    hermes --profile default gateway install   # user service\n    sudo hermes --profile default gateway install --system  # Linux servers: boot-time service\n    hermes --profile default gateway run       # Or run in foreground")
		if profile != "default" && profile != "custom" {
			fmt.Fprint(out, "\n  It serves this profile automatically. If a per-profile service or gateway\n  from an older release is still installed, fold it in (preflight + dry run):\n      hermes --profile default gateway migrate --multiplex --dry-run\n      hermes --profile default gateway migrate --multiplex\n  Check: hermes cron status from this profile should show its ticker heartbeat.\n\n")
		}
	}
	fmt.Fprintf(out, "\n%s\n", s.ActiveSummary(jobs))
	return 0
}

func printTickerHealth(c *Ctx, h cron.TickerHealth, pids []int, restart string) {
	printTitle := func(title, color string) {
		fmt.Fprintln(c.Stdout, config.Color(title, color))
		var ids []string
		for _, pid := range pids {
			ids = append(ids, strconv.Itoa(pid))
		}
		if len(ids) > 0 {
			fmt.Fprintf(c.Stdout, "  PID: %s\n", strings.Join(ids, ", "))
		}
	}
	switch skew := staleTickerRE.FindStringSubmatch(h.Error); {
	case h.Heartbeat < 0:
		printTitle("⚠ Gateway is running but the cron ticker has not reported a heartbeat.", config.ColorYellow)
		fmt.Fprintf(c.Stdout, "  Cron jobs will NOT fire until the ticker writes its first heartbeat.\n  If the gateway just started, wait ~60s and re-run `hermes cron status`.\n  If heartbeat never appears, restart: %s\n", restart)
	case h.Heartbeat > tickerFreshSeconds:
		printTitle(fmt.Sprintf("⚠ Gateway is running but the cron ticker looks STALLED — no heartbeat for %ds (expected every ~60s).", int(h.Heartbeat)), config.ColorYellow)
		fmt.Fprintf(c.Stdout, "  Cron jobs may NOT be firing. Restart: %s\n", restart)
	case strings.HasPrefix(h.Error, "CronTickYielded") && len(skew) > 0:
		printTitle("⚠ Gateway is running STALE code — its cron ticker yields every tick and fires NOTHING.", config.ColorYellow)
		fmt.Fprintln(c.Stdout, config.Color(fmt.Sprintf("  Booted on %s, checkout is now at %s (the code was updated under the running gateway).", skew[1], skew[2]), config.ColorRed))
		fmt.Fprintf(c.Stdout, "  Restart it onto the new code: %s\n", restart)
	case h.Success > tickerFreshSeconds || h.Success < 0 && h.Error != "":
		duration := "yet"
		if h.Success >= 0 {
			duration = fmt.Sprintf("in %ds", int(h.Success))
		}
		printTitle("⚠ Gateway and cron ticker are running, but no tick has succeeded "+duration+" — ticks may be failing.", config.ColorYellow)
		if h.Error != "" {
			fmt.Fprintln(c.Stdout, config.Color("  Last tick error: "+h.Error, config.ColorRed))
			if strings.Contains(h.Error, "Permission denied") {
				fmt.Fprintln(c.Stdout, config.Color("  Hint: jobs.json may be owned by another user (e.g. rewritten by a root `docker exec hermes hermes cron ...`). Fix ownership to match the gateway user, and prefer `docker exec -u <uid>:<gid>`.", config.ColorYellow))
			} else if strings.Contains(h.Error, "Too many open files") || strings.Contains(h.Error, "EMFILE") {
				fmt.Fprintln(c.Stdout, config.Color("  Hint: the ticker hit file-descriptor exhaustion (EMFILE). The scheduler now retries with backoff and attempts fd reclamation, but if the leak persists, restart the gateway to recover scheduling.", config.ColorYellow))
			}
		}
		fmt.Fprintln(c.Stdout, "  Check the gateway log for 'Cron tick error'.")
	default:
		printTitle("✓ Gateway is running — cron jobs will fire automatically", config.ColorGreen)
		fmt.Fprintf(c.Stdout, "  Ticker heartbeat: %ds ago\n", int(h.Heartbeat))
	}
}
