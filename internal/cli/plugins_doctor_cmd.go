package cli

import (
	"fmt"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func init() {
	Register("plugins doctor", cmdPluginsDoctor)
}

func cmdPluginsDoctor(c *Ctx) int {
	target := strArg(c, "target")
	if target == "" {
		target = "."
	}
	ci := boolArg(c, "ci")
	report := plugins.DoctorPlugin(home.Dir(), target)
	fmt.Fprint(c.Stdout, plugins.FormatDoctorOutput(report))
	if ci && !report.OK() {
		return 1
	}
	return 0
}
