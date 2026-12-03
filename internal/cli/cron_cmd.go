package cli

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/cron"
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
	if strArg(c, "run_at") != "" || boolArg(c, "run_now") {
		fmt.Fprintln(c.Stderr, "hermes cron resume --at/--run-now: not implemented yet in hermes-agent-go (see PARITY.md)")
		return 70
	}
	ref := strArg(c, "job_id")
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
	rep, err := s.Tick(time.Now().In(s.Location))
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	fmt.Fprint(c.Stdout, cron.FormatTick(rep))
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
