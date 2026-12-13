package tools

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/approvals"
)

func approvalProfile(env Env) string {
	if env.HermesHome != "" {
		return env.HermesHome
	}
	return env.Home
}

// approvalBypassed covers the two recoverable bypasses. Hardline and protected
// path checks run before this helper and remain unconditional.
func approvalBypassed(env Env) bool {
	return env.YoloEnabled() || approvals.Bypass(approvalProfile(env))
}

func approvedForSession(env Env, pattern string) bool {
	return approvals.Approved(approvalProfile(env), env.TaskID, pattern)
}

// requestApproval returns a canonical choice and whether a human answered.
// Once never persists, session and always use the shared profile-scoped store.
func requestApproval(env Env, pattern, title, description string) (choice string, answered bool) {
	if approvalBypassed(env) || approvedForSession(env, pattern) {
		return "once", false
	}
	if env.Approval == nil {
		return "", false
	}
	choice, answered = env.Approval(pattern, title, description)
	if !answered {
		return "", false
	}
	choice = strings.ToLower(strings.TrimSpace(choice))
	switch choice {
	case "accept", "approved", "allow":
		choice = "once"
	case "once", "session", "always", "deny", "decline", "reject", "cancelled", "cancel", "timeout":
	default:
		return "", false
	}
	if choice == "session" || choice == "always" {
		if err := approvals.Record(approvalProfile(env), env.TaskID, pattern, choice); err != nil {
			return "", false
		}
	}
	return choice, true
}

func approvalGranted(choice string, answered bool) bool {
	if !answered {
		return false
	}
	switch choice {
	case "once", "session", "always", "accept", "approved", "allow":
		return true
	default:
		return false
	}
}
