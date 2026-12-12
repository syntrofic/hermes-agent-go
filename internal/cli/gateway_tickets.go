package cli

import (
	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

func init() {
	Register("gateway", cmdGatewayRun)
	Register("gateway tickets", func(c *Ctx) int {
		return gatewayattach.TicketChannel(home.Dir(), boolArg(c, "probe"), c.Stdin, c.Stdout)
	})
}
