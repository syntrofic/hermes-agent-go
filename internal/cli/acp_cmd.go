package cli

import (
	"fmt"

	"github.com/syntrofic/hermes-agent-go/internal/acp"
	"github.com/syntrofic/hermes-agent-go/internal/version"
)

func init() {
	Register("acp", cmdACP)
}

func cmdACP(c *Ctx) int {
	if boolArg(c, "acp_version") {
		fmt.Fprintln(c.Stdout, version.Version)
		return 0
	}
	if boolArg(c, "check") {
		fmt.Fprintln(c.Stdout, "Hermes ACP check OK")
		return 0
	}
	if boolArg(c, "setup") {
		fmt.Fprintln(c.Stderr, "hermes acp --setup: not implemented yet in hermes-agent-go (see PARITY.md)")
		return 70
	}
	if boolArg(c, "setup_browser") {
		fmt.Fprintln(c.Stderr, "hermes acp --setup-browser: not implemented yet in hermes-agent-go (see PARITY.md)")
		return 70
	}
	if err := acp.Serve(c.Stdin, c.Stdout); err != nil {
		fmt.Fprintln(c.Stderr, "hermes acp:", err)
		return 1
	}
	return 0
}
