package cli

import (
	"fmt"
	"strings"
)

// approveComputerUse adapts the CLI editor to the computer_use approval
// callback. The tools layer persists session and permanent choices.
func (p *vaultPrompts) approveComputerUse(pattern, title, description string) (string, bool) {
	_ = pattern
	return p.approveChoice(title, description)
}

func (p *vaultPrompts) approveCommand(pattern, title, description string) (string, bool) {
	_ = pattern
	return p.approveChoice(title, description)
}

func (p *vaultPrompts) approveChoice(title, description string) (string, bool) {
	fmt.Fprintf(p.c.Stdout, "%s\n%s\n", title, description)
	answer, ok := p.read("[y]es / [s]ession / [a]lways / [N]o: ", false)
	if !ok {
		return "", false
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes", "once":
		return "once", true
	case "s", "session":
		return "session", true
	case "a", "always":
		return "always", true
	case "", "n", "no", "deny":
		return "deny", true
	default:
		return "deny", true
	}
}
