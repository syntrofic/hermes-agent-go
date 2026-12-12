package cli

import (
	"fmt"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/estop"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() {
	Register("pause", cmdPause)
	Register("resume", cmdResume)
	Register("monitoring", cmdMonitoring)
	Register("monitoring status", cmdMonitoring)
}
func cmdPause(c *Ctx) int {
	dir := home.Dir()
	verb := "Hermes paused"
	if estop.Engaged(dir) {
		verb = "Still paused"
	}
	if err := estop.Engage(dir, strArg(c, "reason")); err != nil {
		fmt.Fprintln(c.Stderr, err)
		return 1
	}
	if reason := estop.Reason(dir); reason != "" {
		verb += " — reason: " + reason
	}
	fmt.Fprintln(c.Stdout, "⏸️  "+verb)
	fmt.Fprintln(c.Stdout, "    sentinel: "+estop.Path(dir))
	fmt.Fprintln(c.Stdout, "    Cron dispatch, kanban dispatch, and new gateway turns (messaging and interactive\n    CLI, TUI and Desktop turns alike) are on hold. In-flight work keeps running.\n    Run `hermes resume` to lift the pause.")
	return 0
}
func cmdResume(c *Ctx) int {
	if estop.Disengage(home.Dir()) {
		fmt.Fprintln(c.Stdout, "▶️  Hermes resumed — dispatch picks up on the next tick.")
	} else {
		fmt.Fprintf(c.Stdout, "Hermes is not paused (no sentinel at %s).\n", estop.Path(home.Dir()))
	}
	return 0
}
func cmdMonitoring(c *Ctx) int {
	cfg, _ := config.Load(home.ConfigPath())
	sub := func(p *pyval.Map, key string) *pyval.Map {
		if p == nil {
			return nil
		}
		m, _ := p.M[key].(*pyval.Map)
		return m
	}
	value := func(p *pyval.Map, key string, def any) any {
		if p != nil {
			if v, ok := p.M[key]; ok {
				return v
			}
		}
		return def
	}
	mon := sub(cfg, "monitoring")
	gh := sub(mon, "gateway_health_export")
	otlp := sub(sub(mon, "export"), "otlp")
	on := func(k string) string {
		if value(gh, k, true) == true {
			return "on"
		}
		return "off"
	}
	enabled := value(gh, "enabled", false) == true
	label := "disabled"
	if enabled {
		label = "enabled"
	}
	w := c.Stdout
	fmt.Fprintln(w, "Gateway monitoring")
	fmt.Fprintf(w, "  Health export:  %s (monitoring.gateway_health_export.enabled)\n", label)
	if enabled {
		fmt.Fprintf(w, "    Metrics:            %s (interval %vs)\n", on("metrics_enabled"), value(gh, "export_interval_seconds", 60))
		fmt.Fprintf(w, "    Diagnostic events:  %s\n", on("diagnostic_events_enabled"))
		fmt.Fprintf(w, "    Warning/error logs: %s (interval %vs)\n", on("warning_error_events_enabled"), value(gh, "logs_export_interval_seconds", 5))
		fmt.Fprintln(w, "    Content safety:     always on (rendered messages are never exported; not configurable)")
	}
	if endpoint, _ := value(otlp, "endpoint", "").(string); endpoint != "" && value(otlp, "enabled", false) == true {
		fmt.Fprintln(w, "  OTLP endpoint:  "+endpoint)
	} else {
		fmt.Fprintln(w, "  OTLP endpoint:  not configured (monitoring.export.otlp)")
	}
	fmt.Fprintln(w, "  OTel SDK:       not installed (optional extra: hermes-agent[otlp])")
	fmt.Fprintln(w, "\n  Scope: gateway service health + redacted diagnostics only.")
	fmt.Fprintln(w, "  No prompts, messages, tool args/results, usage analytics, or traces.")
	return 0
}
