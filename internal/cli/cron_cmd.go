package cli

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/cron"
	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

func init() {
	Register("cron", cmdCronList)
	Register("cron list", cmdCronList)
	Register("cron create", cmdCronCreate)
	Register("cron add", cmdCronCreate)
	Register("cron pause", cmdCronPause)
	Register("cron resume", cmdCronResume)
	Register("cron remove", cmdCronRemove)
	Register("cron rm", cmdCronRemove)
	Register("cron delete", cmdCronRemove)
	Register("cron tick", cmdCronTick)
}

func cronStore() *cron.Store {
	s := cron.NewStore(home.Dir())
	s.Location = time.Local
	tz := strings.TrimSpace(os.Getenv("HERMES_TIMEZONE"))
	if tz == "" {
		if cfg, err := config.LoadUser(home.ConfigPath()); err == nil {
			tz, _ = cfg.M["timezone"].(string)
		}
	}
	if tz == "" {
		tz = strings.TrimSpace(os.Getenv("TZ"))
	}
	if tz != "" {
		if zone, err := time.LoadLocation(tz); err == nil {
			s.Location = zone
		}
	}
	return s
}

func cmdCronList(c *Ctx) int {
	s := cronStore()
	jobs, err := s.List()
	if err != nil {
		fmt.Fprint(c.Stdout, cron.FormatCreateError(err))
		return 1
	}
	fmt.Fprint(c.Stdout, cron.FormatList(jobs, cron.ActiveProfileName(home.Dir()), boolArg(c, "all"), time.Now().In(s.Location)))
	return 0
}

func cmdCronCreate(c *Ctx) int {
	schedule := strings.TrimSpace(strArg(c, "schedule"))
	if schedule == "" {
		fmt.Fprint(c.Stdout, cron.FormatCreateError(fmt.Errorf("schedule is required")))
		return 1
	}
	opts := cron.CreateOpts{
		Prompt:        strArg(c, "prompt"),
		Name:          strArg(c, "name"),
		Schedule:      schedule,
		Skills:        stringListArg(c, "skills"),
		Model:         strArg(c, "model"),
		Provider:      strArg(c, "model_provider"),
		Deliver:       strArg(c, "deliver"),
		Script:        strArg(c, "script"),
		Workdir:       strArg(c, "workdir"),
		Timezone:      strArg(c, "timezone"),
		NoAgent:       boolArg(c, "no_agent"),
		Paused:        boolArg(c, "paused"),
		MonitorScript: strArg(c, "monitor_script"),
		MonitorURL:    strArg(c, "monitor_url"),
	}
	if skill := strings.TrimSpace(strArg(c, "skill")); skill != "" {
		opts.Skills = append([]string{skill}, opts.Skills...)
	}
	if flag, ok := c.Args["catch_up"].(bool); ok {
		opts.CatchUp = &flag
	}
	if v, ok := intPtrArg(c, "grace_minutes"); ok {
		opts.GraceMinutes = v
	}
	job, err := cronStore().Create(opts)
	if err != nil {
		fmt.Fprint(c.Stdout, cron.FormatCreateError(err))
		return 1
	}
	fmt.Fprint(c.Stdout, cron.FormatCreate(job))
	return 0
}

func cmdCronPause(c *Ctx) int {
	return cronAction(c, "pause", "Paused", func(s *cron.Store, ref string) (cron.Job, error) {
		return s.Pause(ref)
	})
}

func cmdCronRemove(c *Ctx) int {
	return cronAction(c, "remove", "Removed", func(s *cron.Store, ref string) (cron.Job, error) {
		return s.Remove(ref)
	})
}

func cmdCronResume(c *Ctx) int {
	ref := strArg(c, "job_id")
	at, now := strArg(c, "run_at"), boolArg(c, "run_now")
	if at != "" && now {
		fmt.Fprintln(c.Stdout, config.Color("Use exactly one of --at or --run-now.", config.ColorRed))
		return 1
	}
	if at != "" || now {
		job, err := cronStore().RearmOneshot(ref, at)
		if err != nil {
			fmt.Fprintln(c.Stdout, config.Color("Failed to re-arm job: "+err.Error(), config.ColorRed))
			return 1
		}
		if job == nil {
			fmt.Fprintln(c.Stdout, config.Color("Job not found: "+ref, config.ColorRed))
			return 1
		}
		fmt.Fprintln(c.Stdout, config.Color(fmt.Sprintf("Re-armed job: %s (%s)", job.Name, ref), config.ColorGreen))
		fmt.Fprintf(c.Stdout, "  Next run: %s\n", cron.JobNextRun(*job))
		return 0
	}
	job, err := cronStore().Resume(ref)
	if err != nil {
		fmt.Fprint(c.Stdout, cron.FormatActionError("resume", err))
		return 1
	}
	fmt.Fprint(c.Stdout, cron.FormatResume(job, ref))
	return 0
}

func cmdCronTick(c *Ctx) int {
	s := cronStore()
	err := s.HeadlessTick(context.Background(), func() string {
		if strings.TrimSpace(os.Getenv("HERMES_TUI_GATEWAY_URL")) != "" {
			return ""
		}
		d, err := gatewayattach.DiscoverEndpoint(s.Home, 5*time.Second)
		if err == nil && d.State == gatewayattach.StateReady {
			return ""
		}
		if d.State == gatewayattach.StateAbsent || d.State == "" {
			return cron.GatewayDownHint
		}
		reason := string(d.State)
		if d.ReasonCode != "" {
			reason += " (" + d.ReasonCode + ")"
		}
		return "the gateway is " + reason + ", so agent jobs cannot fire; they run at the next tick once it is ready. Check it with `hermes gateway status`."
	}, nil)
	if err != nil {
		fmt.Fprintln(c.Stdout, config.Color("✗ Cron tick failed: "+err.Error(), config.ColorRed))
		fmt.Fprintln(c.Stdout, "  Check `hermes cron status` and the gateway log for details.")
		return 1
	}
	return 0
}

func cronAction(c *Ctx, action, verb string, fn func(*cron.Store, string) (cron.Job, error)) int {
	ref := strArg(c, "job_id")
	job, err := fn(cronStore(), ref)
	if err != nil {
		fmt.Fprint(c.Stdout, cron.FormatActionError(action, err))
		return 1
	}
	fmt.Fprint(c.Stdout, cron.FormatAction(verb, job.Name, ref))
	return 0
}

func stringListArg(c *Ctx, key string) []string {
	v, ok := c.Args[key]
	if !ok || v == nil {
		return nil
	}
	switch t := v.(type) {
	case []string:
		return t
	case string:
		if strings.TrimSpace(t) == "" {
			return nil
		}
		return []string{t}
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func intPtrArg(c *Ctx, key string) (*int, bool) {
	v, ok := c.Args[key]
	if !ok || v == nil {
		return nil, false
	}
	switch t := v.(type) {
	case int:
		return &t, true
	case int64:
		n := int(t)
		return &n, true
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return nil, false
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			return nil, false
		}
		return &n, true
	default:
		return nil, false
	}
}
