package tuigateway

import (
	"github.com/syntrofic/hermes-agent-go/internal/onboarding"
)

// Official methods_onboarding.py: state / set_run / skip (start is a follow-up).

func init() {
	Register("onboarding.state", func(c Conn, rid any, params map[string]any) any {
		assumeFresh := params["assume_fresh"] == true
		return OK(rid, onboarding.State(assumeFresh))
	})

	Register("onboarding.set_run", func(c Conn, rid any, params map[string]any) any {
		run, ok := params["run"].(bool)
		if !ok {
			return Err(rid, 4002, "onboarding.set_run requires a boolean 'run'")
		}
		mark := params["mark_profile_offered"] == true
		if err := onboarding.SetRun(run, mark); err != nil {
			return Err(rid, 5077, err.Error())
		}
		return OK(rid, onboarding.State(false))
	})

	Register("onboarding.skip", func(c Conn, rid any, params map[string]any) any {
		// Without a live session registry entry, official _sess_nowait → 4001.
		return Err(rid, 4001, "session not found")
	})
}

func init() {
	Register("onboarding.start", func(c Conn, rid any, params map[string]any) any {
		// Official _claim_before_run: non-desktop backends raise 5080.
		return Err(rid, 5080, "First-run onboarding starts only in the Desktop app on this machine.")
	})
}
