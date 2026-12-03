package cli

import (
	"fmt"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
)

func init() {
	Register("mcp list", cmdMcpList)
}

func cmdMcpList(c *Ctx) int {
	user, err := config.LoadUser(home.ConfigPath())
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	fmt.Fprint(c.Stdout, mcp.FormatList(mcp.ServersFromUserConfig(user)))
	return 0
}
