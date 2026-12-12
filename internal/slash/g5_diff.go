package slash

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/worktree"
)

func cmdDiff(args, _ string, env *Env) Result {
	if !env.LocalDiff || env.WorkingDir == "" {
		return textResult("  A local terminal is required for /diff.")
	}
	words, err := proc.ShlexSplit(args)
	if err != nil {
		words = strings.Fields(args)
	}
	mode, stat := "working", false
	var paths []string
	for _, word := range words {
		switch strings.ToLower(word) {
		case "--stat", "stat":
			stat = true
		case "staged", "--staged", "cached", "--cached":
			mode = "staged"
		case "all", "--all", "head":
			mode = "all"
		case "working":
			mode = "working"
		case "session":
			mode = "session"
		default:
			paths = append(paths, word)
		}
	}
	if mode == "session" {
		if !env.HasAgent {
			return textResult("  No active agent session.")
		}
		if env.SessionDiff != nil {
			return textResult(env.SessionDiff(stat))
		}
		return textResult("  Checkpoints are not enabled, so there's no session baseline.\n  Enable with: hermes --checkpoints\n  Or in config.yaml: checkpoints: { enabled: true }\n  (Plain /diff still works — it uses git directly.)")
	}
	d, e := worktree.CollectWorkingDiff(env.WorkingDir, mode, paths)
	if e != nil {
		return textResult("  " + e.Error())
	}
	if d.Stat == "" && d.Diff == "" && len(d.Untracked) == 0 {
		return textResult("  No changes.")
	}
	var b strings.Builder
	if d.Stat != "" {
		label := map[string]string{"working": "Unstaged", "staged": "Staged", "all": "All (vs HEAD)"}[mode]
		fmt.Fprintf(&b, "\n  %s:\n%s\n", label, d.Stat)
	}
	if n := len(d.Untracked); n > 0 {
		b.WriteString("\n  Untracked:\n")
		for _, rel := range d.Untracked[:min(20, n)] {
			fmt.Fprintf(&b, "    + %s\n", rel)
		}
		if n > 20 {
			fmt.Fprintf(&b, "    ... and %d more\n", n-20)
		}
	}
	if d.Diff != "" && !stat {
		lines := strings.Split(d.Diff, "\n")
		fmt.Fprintf(&b, "\n%s\n", strings.Join(lines[:min(400, len(lines))], "\n"))
		if n := len(lines) - 400; n > 0 {
			fmt.Fprintf(&b, "\n  ... (%d more lines — run /diff --stat for a summary)\n", n)
		}
	}
	return Result{Output: strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return '�'
		}
		return r
	}, b.String())}
}
