package cli

import (
	"bytes"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

// Parse only the curator namespace. Slash arguments must not select a
// different top-level command, switch a profile or start a new REPL.
func slashCurator(c *Ctx, raw string) string {
	argv, err := proc.ShlexSplit(raw)
	if err != nil {
		return err.Error() + "\n"
	}
	root, err := Root()
	if err != nil {
		return err.Error() + "\n"
	}
	argv = append([]string{"curator"}, argv...)
	args, pe := root.Parse(argv)
	if pe != nil {
		return pe.Stdout + pe.Stderr
	}
	path := commandPath(root, argv, args)
	h := handlers[path]
	if h == nil || path != "curator" && !strings.HasPrefix(path, "curator ") {
		return "Unknown curator command.\n"
	}
	var out bytes.Buffer
	sub := &Ctx{Args: args, Argv: argv, Stdin: c.Stdin, Stdout: &out, Stderr: &out}
	switch path {
	case "curator archive", "curator adopt", "curator purge", "curator rollback", "curator prune", "curator run":
		sub.Stdout = c.Stdout
		sub.Stderr = c.Stderr
	}
	h(sub)
	return out.String()
}
