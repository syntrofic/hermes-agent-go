package cli

import "strings"

// dashboardGatewayPlan exposes the same preflight as gateway migrate. Keep
// unknown service owners null rather than attributing one to the current UID.
func dashboardGatewayPlan() map[string]any { return gatewayMigrationPlan().dashboard() }

func (p *gatewayMigration) dashboard() map[string]any {
	profiles := []map[string]any{}
	standalone := false
	for _, item := range p.profiles {
		units := []map[string]any{}
		for _, s := range item.services {
			kind, _, _ := strings.Cut(s.Manager(), " ")
			units = append(units, map[string]any{"kind": kind, "system": s.System})
		}
		var pid, unit any
		if item.PID > 0 {
			pid = item.PID
		}
		if len(units) > 0 {
			unit = units[0]
		}
		standalone = standalone || !item.IsDefault && (pid != nil || unit != nil)
		profiles = append(profiles, map[string]any{"profile": item.Name, "home": item.Path, "pid": pid, "service": unit, "services": units, "uid": nil, "runtime_home": nil, "run_as_user": nil})
	}
	return map[string]any{
		"default_home": p.root, "profiles": profiles, "standalone_by_config": append([]string{}, p.excluded...),
		"multiplex_flag_on": p.flag, "live_served": p.served, "already_multiplexed": p.converged,
		"interrupted": p.interrupted, "blockers": append([]string{}, p.blockers...), "notices": append([]string{}, p.notices...),
		"eligible": len(p.profiles) >= 2 && standalone && !p.converged && len(p.blockers) == 0,
		"command":  "hermes gateway migrate --multiplex",
	}
}
