package cli

import (
	"fmt"

	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

func init() {
	Register("gateway status", cmdGatewayStatus)
	Register("gateway list", cmdGatewayList)
	Register("status", cmdAgentStatus)
}

func cmdGatewayStatus(c *Ctx) int {
	if boolArg(c, "deep") || boolArg(c, "full") || boolArg(c, "system") {
		// Official --deep may dump journalctl (secrets) and --system talks to
		// the service manager. This slice stays file-local typography only.
		fmt.Fprintln(c.Stderr, "hermes gateway status --deep/--full/--system: not implemented yet in hermes-agent-go (see PARITY.md)")
		return 70
	}
	snap := gateway.ProbeHome(home.Dir())
	fmt.Fprint(c.Stdout, gateway.FormatGatewayStatus(snap, gateway.HostKind(), gateway.ListProfiles()))
	return 0
}

func cmdGatewayList(c *Ctx) int {
	fmt.Fprint(c.Stdout, gateway.FormatGatewayList(gateway.ListProfiles(), gateway.ActiveProfileName()))
	return 0
}

func cmdAgentStatus(c *Ctx) int {
	if boolArg(c, "deep") || boolArg(c, "full") {
		// Official --deep dials OpenRouter with the live API key and probes
		// 127.0.0.1:18789; --full includes that section plus credential rows.
		fmt.Fprintln(c.Stderr, "hermes status --full/--deep: not implemented yet in hermes-agent-go (see PARITY.md)")
		return 70
	}
	snap := gateway.ProbeHome(home.Dir())
	text := "stopped"
	if snap.Running {
		text = "running"
	}
	fmt.Fprint(c.Stdout, gateway.FormatAgentStatus(
		gateway.ConfiguredModelLabel(),
		gateway.ConfiguredProviderLabel(),
		nil, // file-only: authenticated provider inventory is a leftover
		gateway.ConnectedLabels(),
		snap.Running,
		text,
		gateway.CronJobSummary(home.Dir()),
	))
	return 0
}
