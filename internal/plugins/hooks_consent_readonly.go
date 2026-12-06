package plugins

import (
	"fmt"
	"strings"
	"time"
)

// ScriptExtensions is shell_hooks._SCRIPT_EXTENSIONS.
var ScriptExtensions = []string{
	".sh", ".bash", ".zsh", ".fish", ".py", ".pyw", ".rb", ".pl", ".lua", ".js", ".mjs", ".cjs", ".ts",
}

// ConsentPromptBanner is the TTY consent print block (no input() / no write).
func ConsentPromptBanner(event, command string) string {
	return fmt.Sprintf(
		"\n⚠ Hermes is about to register a shell hook that will run a\n  command on your behalf.\n\n"+
			"    Event:   %s\n    Command: %s\n\n"+
			"  Commands run with your full user credentials.  Only approve\n  commands you trust.",
		event, command)
}

// ConsentPromptQuestion is the input() prompt string.
func ConsentPromptQuestion() string {
	return "Allow this hook to run? [y/N]: "
}

// ConsentAnswerAccepted is whether a stripped/lowercased answer grants consent.
func ConsentAnswerAccepted(answer string) bool {
	switch strings.TrimSpace(strings.ToLower(answer)) {
	case "y", "yes":
		return true
	default:
		return false
	}
}

// ConsentPromptOutcome describes the read-only resolution of _prompt_and_record
// without TTY I/O or allowlist writes.
type ConsentPromptOutcome struct {
	Granted      bool
	AutoApproved bool
	BannerShown  bool
	Banner       string
}

// ResolveConsentPrompt mirrors _prompt_and_record over fixtures.
// acceptHooks → auto-approve (no banner). non-TTY → deny. Else banner + answer.
func ResolveConsentPrompt(event, command string, acceptHooks, isTTY bool, answer string) ConsentPromptOutcome {
	if acceptHooks {
		return ConsentPromptOutcome{Granted: true, AutoApproved: true}
	}
	if !isTTY {
		return ConsentPromptOutcome{}
	}
	banner := ConsentPromptBanner(event, command)
	return ConsentPromptOutcome{
		Granted:     ConsentAnswerAccepted(answer),
		BannerShown: true,
		Banner:      banner,
	}
}

// ConsentGateOutcome is the allowlisted / accept / prompt branch of _consented (no write).
type ConsentGateOutcome struct {
	Consented    bool
	FromAllowlist bool
	Prompt       *ConsentPromptOutcome // non-nil when prompt path considered
}

// ResolveConsentGate mirrors _consented over fixture allowed set (no record / no TTY).
func ResolveConsentGate(spec ShellHookSpec, allowed map[[2]string]struct{}, accept, prompt, isTTY bool, answer string) ConsentGateOutcome {
	pair := ConsentPairKey(spec)
	if _, ok := allowed[pair]; ok {
		return ConsentGateOutcome{Consented: true, FromAllowlist: true}
	}
	if !(accept || prompt) {
		return ConsentGateOutcome{}
	}
	// accept → auto-approve (no TTY). prompt → banner only when isTTY.
	var po ConsentPromptOutcome
	if accept {
		po = ResolveConsentPrompt(spec.Event, spec.Command, true, false, "")
	} else {
		po = ResolveConsentPrompt(spec.Event, spec.Command, false, isTTY, answer)
	}
	return ConsentGateOutcome{Consented: po.Granted, Prompt: &po}
}

// BuildAllowlistEntryShape is the _record_approval entry dict shape (fixture; no write).
// approvedAt / scriptMtime empty → omit or use provided; caller supplies ISO strings.
func BuildAllowlistEntryShape(event, command, approvedAt string, scriptMtime *string) map[string]any {
	entry := map[string]any{
		"event":       event,
		"command":     command,
		"approved_at": approvedAt,
	}
	if scriptMtime != nil {
		entry["script_mtime_at_approval"] = *scriptMtime
	} else {
		entry["script_mtime_at_approval"] = nil
	}
	return entry
}

// FormatUTCNowISO approximates _utc_now_iso for a fixture instant (RFC3339 → Z).
func FormatUTCNowISO(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05Z")
}

// CommandScriptPath is shell_hooks._command_script_path over a simple argv split.
// Uses whitespace split for TESTONLY fixtures (no expanduser / no FS).
func CommandScriptPath(command string) string {
	parts := strings.Fields(command)
	if len(parts) == 0 {
		return command
	}
	for _, p := range parts {
		low := strings.ToLower(p)
		for _, ext := range ScriptExtensions {
			if strings.HasSuffix(low, ext) {
				return p
			}
		}
	}
	for _, p := range parts {
		if strings.Contains(p, "/") || strings.HasPrefix(p, "~") {
			return p
		}
	}
	return parts[0]
}

// AllowlistPersistFailedWarning is save_allowlist OSError warning (fixture path; no write).
func AllowlistPersistFailedWarning(allowlistPath, errText string) string {
	return fmt.Sprintf(
		"Failed to persist shell hook allowlist to %s: %s. The approval holds for this process "+
			"only (a gateway keeps a launch's --accept-hooks until it restarts); a gateway session "+
			"opened from a CLI prompt skips the hook, and the next run re-prompts.",
		allowlistPath, errText)
}

// HooksListMtimeDriftWarning is the list-view script-modified warning.
func HooksListMtimeDriftWarning(mtimeAt, mtimeNow string) string {
	return fmt.Sprintf(
		"      ⚠ script modified since approval (was %s, now %s) — run `hermes hooks doctor` to re-validate",
		mtimeAt, mtimeNow)
}

// RevokeApprovalsForCommand filters a fixture approvals list (no write); returns kept + removed count.
func RevokeApprovalsForCommand(approvals []any, command string) (kept []any, removed int) {
	for _, e := range approvals {
		if ShellHookEntryMatches(e, nil, command) {
			removed++
			continue
		}
		kept = append(kept, e)
	}
	return kept, removed
}

// SelectConsentedSpecs filters specs that pass ResolveConsentGate (fixture; no register).
func SelectConsentedSpecs(specs []ShellHookSpec, allowed map[[2]string]struct{}, accept, prompt, isTTY bool, answers map[[2]string]string) []ShellHookSpec {
	var out []ShellHookSpec
	for _, s := range specs {
		ans := answers[ConsentPairKey(s)]
		g := ResolveConsentGate(s, allowed, accept, prompt, isTTY, ans)
		if g.Consented {
			out = append(out, s)
		}
	}
	return out
}
