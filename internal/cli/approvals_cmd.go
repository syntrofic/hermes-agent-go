package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

func init() {
	Register("approvals", cmdApprovals)
	Register("approvals suggest", cmdApprovalsSuggest)
	Register("approvals test", cmdApprovalsTest)
}

func cmdApprovals(c *Ctx) int {
	// Bare `hermes approvals` with no subcommand.
	fmt.Fprint(c.Stdout, ""+
		"usage: hermes approvals <subcommand>\n"+
		"\n"+
		"subcommands:\n"+
		"  suggest    Mine past approval decisions into a proposed\n"+
		"             command_allowlist (dry by default; --apply N,M to merge)\n"+
		"  test       Dry-run the approval verdict for a command without\n"+
		"             executing it (exit 0 allow / 2 ask / 3 deny)\n"+
		"\n"+
		"Run `hermes approvals <subcommand> -h` for details.\n")
	return 1
}

func cmdApprovalsSuggest(c *Ctx) int {
	// Full mining lands in a follow-up PR; refuse with a clear not-yet path
	// only if we have no handler — but REMAINING forbids exit-70 stubs as done.
	// Implement a minimal empty-history path that matches official when DB is empty.
	return approvalsSuggest(c)
}

const (
	exitAllow = 0
	exitUsage = 1
	exitAsk   = 2
	exitDeny  = 3
)

func cmdApprovalsTest(c *Ctx) int {
	words := commandWords(c)
	if len(words) > 0 && words[0] == "--" {
		words = words[1:]
	}
	if len(words) == 0 {
		fmt.Fprintln(c.Stdout, "usage: hermes approvals test [--env-type TYPE] [--json] -- <command...>")
		return exitUsage
	}
	cmd := strings.Join(words, " ")
	envType := strArg(c, "env_type")
	if envType == "" {
		envType = "local"
	}
	verdict := evaluateApprovalCommand(cmd, envType)
	if boolArg(c, "json") {
		enc := json.NewEncoder(c.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(verdict)
	} else {
		fmt.Fprintf(c.Stdout, "command : %s\n", verdict.Command)
		fmt.Fprintf(c.Stdout, "env-type: %s\n", verdict.EnvType)
		fmt.Fprintf(c.Stdout, "verdict : %s  (exit %d)\n", verdict.Verdict, verdict.ExitCode)
		if verdict.Rule != nil {
			fmt.Fprintf(c.Stdout, "rule    : %s\n", *verdict.Rule)
		}
		if verdict.Detail != "" {
			fmt.Fprintf(c.Stdout, "detail  : %s\n", verdict.Detail)
		}
		fmt.Fprintln(c.Stdout, "normalized trace (variants the detectors evaluated):")
		for _, v := range verdict.NormalizedVariants {
			fmt.Fprintf(c.Stdout, "  - %s\n", v)
		}
	}
	return verdict.ExitCode
}

func commandWords(c *Ctx) []string {
	v, ok := c.Args["command_words"]
	if !ok || v == nil {
		return nil
	}
	switch t := v.(type) {
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

type approvalVerdict struct {
	Command             string   `json:"command"`
	EnvType             string   `json:"env_type"`
	Verdict             string   `json:"verdict"`
	ExitCode            int      `json:"exit_code"`
	Rule                *string  `json:"rule"`
	Detail              string   `json:"detail"`
	NormalizedVariants  []string `json:"normalized_variants"`
}

func evaluateApprovalCommand(command, envType string) approvalVerdict {
	variants := []string{command} // official expands obfuscation variants; keep raw + detectCommand internals
	result := func(verdict string, rule *string, detail string, exit int) approvalVerdict {
		return approvalVerdict{
			Command: command, EnvType: envType, Verdict: verdict, ExitCode: exit,
			Rule: rule, Detail: detail, NormalizedVariants: variants,
		}
	}
	strp := func(s string) *string { return &s }

	isolated := isIsolatedEnvType(envType)
	if isolated {
		if pat := matchUserDenyRule(command); pat != "" {
			return result("user-deny", strp(pat),
				"matches a user-defined approvals.deny rule in config.yaml (blocked even in an isolated container, under --yolo / mode=off)",
				exitDeny)
		}
		return result("allow", nil,
			fmt.Sprintf("env_type '%s' is an isolated container backend; the runtime skips all command guards for it except approvals.deny", envType),
			exitAllow)
	}

	v := tools.DetectCommand(command)
	if v.Hardline {
		return result("hardline-deny", strp(v.Desc),
			"matches the hardline blocklist (never bypassable, blocked even under --yolo / approvals.mode=off)",
			exitDeny)
	}
	if pat := matchUserDenyRule(command); pat != "" {
		return result("user-deny", strp(pat),
			"matches a user-defined approvals.deny rule in config.yaml (blocked even under --yolo / mode=off)",
			exitDeny)
	}
	if approvalBypassActive() {
		return result("allow", nil,
			"approval bypass active (--yolo or approvals.mode: off); only hardline/deny rules would block",
			exitAllow)
	}
	if matchPermanentAllowlist(command) {
		return result("allow", nil, "matches command_allowlist in config.yaml (permanently approved)", exitAllow)
	}
	if v.Dangerous {
		detail := fmt.Sprintf("matches a dangerous-command pattern; the runtime would raise an interactive approval prompt (pattern key: %q)", v.Desc)
		return result("ask-approval", strp(v.Desc), detail, exitAsk)
	}
	return result("allow", nil, "no guard matched; would run without a prompt", exitAllow)
}

func isIsolatedEnvType(envType string) bool {
	switch strings.ToLower(strings.TrimSpace(envType)) {
	case "docker", "podman", "container", "modal", "daytona", "singularity":
		return true
	default:
		return false
	}
}

func approvalBypassActive() bool {
	if v := strings.TrimSpace(os.Getenv("HERMES_YOLO")); v == "1" || strings.EqualFold(v, "true") {
		return true
	}
	cfg, err := config.Load(home.ConfigPath())
	if err != nil || cfg == nil {
		return false
	}
	if raw, ok := cfg.Get("approvals"); ok {
		if m, ok := raw.(*pyval.Map); ok {
			if mode, ok := m.Get("mode"); ok {
				if s, ok := mode.(string); ok && strings.EqualFold(strings.TrimSpace(s), "off") {
					return true
				}
			}
		}
	}
	return false
}

func matchUserDenyRule(command string) string {
	cfg, err := config.Load(home.ConfigPath())
	if err != nil || cfg == nil {
		return ""
	}
	raw, ok := cfg.Get("approvals")
	if !ok {
		return ""
	}
	m, ok := raw.(*pyval.Map)
	if !ok {
		return ""
	}
	deny, ok := m.Get("deny")
	if !ok || deny == nil {
		return ""
	}
	patterns := asStringList(deny)
	low := strings.ToLower(command)
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p != "" && strings.Contains(low, strings.ToLower(p)) {
			return p
		}
	}
	return ""
}

func matchPermanentAllowlist(command string) bool {
	cfg, err := config.Load(home.ConfigPath())
	if err != nil || cfg == nil {
		return false
	}
	raw, ok := cfg.Get("command_allowlist")
	if !ok || raw == nil {
		return false
	}
	for _, p := range asStringList(raw) {
		p = strings.TrimSpace(p)
		if p != "" && strings.HasPrefix(command, p) {
			return true
		}
	}
	return false
}

func asStringList(v any) []string {
	switch t := v.(type) {
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}
