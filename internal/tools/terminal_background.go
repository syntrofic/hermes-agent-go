package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

type terminalOpts struct {
	background, pty, persist, notify bool
	auto, promote                    bool
	timeout, cap, heartbeat          int
	patterns                         []string
}

func timeoutEnv(name string, fallback int) int {
	n, err := strconv.Atoi(os.Getenv(name))
	if err != nil || n < 1 || int64(n) > (1<<63-1)/int64(time.Second) {
		return fallback
	}
	return n
}

func terminalPatterns(v any) ([]string, bool) {
	switch v := v.(type) {
	case []string:
		return append([]string(nil), v...), true
	case []any:
		out := make([]string, 0, len(v))
		for _, s := range v {
			p, ok := s.(string)
			if !ok {
				return nil, false
			}
			out = append(out, p)
		}
		return out, true
	}
	return nil, false
}

func terminalOptions(a map[string]any) (terminalOpts, string) {
	o := terminalOpts{
		background: argBool(a, "background", false), pty: argBool(a, "pty", false),
		notify: argBool(a, "notify_on_complete", false), persist: argBool(a, "persist_on_release", false),
		timeout: argInt(a, "timeout", timeoutEnv("TERMINAL_TIMEOUT", defaultTerminalTimeout)),
		cap:     timeoutEnv("TERMINAL_MAX_FOREGROUND_TIMEOUT", foregroundMaxTimeout),
	}
	if _, ok := a["command"]; !ok {
		if _, stray := a["code"]; stray {
			return o, "terminal received a 'code' parameter, but it requires a shell command in 'command'. Use execute_code(code=...) for Python; for shell, retry as terminal(command=...)."
		}
	}
	o.patterns, _ = terminalPatterns(a["watch_patterns"])
	const heartbeatError = "heartbeat must be a whole number of seconds (0 disables; positive values are clamped to min 60)."
	if v := a["heartbeat"]; v != nil && v != false {
		o.heartbeat = argInt(a, "heartbeat", -1)
		switch v := v.(type) {
		case float64:
			if float64(o.heartbeat) != v {
				return o, heartbeatError
			}
		case int, json.Number:
		default:
			return o, heartbeatError
		}
		if o.heartbeat < 0 || int64(o.heartbeat) > (1<<63-1)/int64(time.Second) {
			return o, heartbeatError
		}
	}
	if !o.background {
		patterns, _ := terminalPatterns(a["notify"])
		if o.notify || len(o.patterns) != 0 || len(patterns) != 0 || argBool(a, "notify", false) {
			return o, "notify only applies to background commands (foreground results return directly). Either drop it, or run as terminal(command=..., background=true, notify=...)."
		}
		o.heartbeat = 0
		if o.pty {
			return o, "pty requires background=true (a PTY session is interacted with via process_manage(action='write'/'submit'), which needs a tracked background process). Retry as terminal(command=..., background=true, pty=true)."
		}
		if o.persist {
			return o, "persist_on_release only applies to background commands (a foreground process is awaited inline and has nothing to persist). Retry as terminal(command=..., background=true, persist_on_release=true)."
		}
	}
	switch notify := a["notify"].(type) {
	case nil:
	case bool:
		o.notify, o.patterns = notify, nil
	default:
		patterns, ok := terminalPatterns(notify)
		if !ok {
			return o, "notify must be true/false (notify on exit) or a list of strings (notify on output pattern match)."
		}
		o.notify, o.patterns = false, patterns
	}
	if o.heartbeat > 0 {
		o.notify = true
		o.heartbeat = max(60, o.heartbeat)
	}
	return o, ""
}

var (
	nonBackgroundAmp = regexp.MustCompile(`&&|[<>]&(?:\d+|-)?|&>>?|\|&`)
	trailingAmpOnly  = regexp.MustCompile(`\s&\s*$`)
	terminalQuotes   = regexp.MustCompile("'[^']*'|\"(?:[^\"\\\\]|\\\\.)*\"|\x60[^\x60]*\x60")
)

// Only convert a single trailing &. Executable substitutions can hide an
// independent background job. Approval must see the very command we execute.
func trailingAmpCommand(command string) (string, bool) {
	trimmed := strings.TrimRight(command, " \t\r\n")
	if !strings.HasSuffix(trimmed, "&") || strings.ContainsAny(command, "\x60\r\n") ||
		strings.Contains(command, "$(") || strings.Contains(command, "<(") || strings.Contains(command, ">(") {
		return "", false
	}
	unquoted := terminalQuotes.ReplaceAllString(trimmed, "''")
	if !trailingAmpOnly.MatchString(unquoted) {
		return "", false
	}
	body := strings.TrimSuffix(unquoted, "&")
	if strings.ContainsAny(body, ";#") || gatewayAmp.MatchString(body) || shellLevelBackgroundRe.MatchString(body) ||
		strings.Contains(nonBackgroundAmp.ReplaceAllString(body, ""), "&") {
		return "", false
	}
	stripped := strings.TrimSuffix(trimmed, "&")
	for len(stripped) > 0 && strings.ContainsAny(stripped[len(stripped)-1:], " \t") {
		prefix := stripped[:len(stripped)-1]
		if (len(prefix)-len(strings.TrimRight(prefix, "\\")))%2 == 1 {
			break
		}
		stripped = prefix
	}
	if strings.TrimSpace(stripped) == "" || detectCommand(command) != detectCommand(stripped) {
		return "", false
	}
	return stripped, true
}

func rejectInlineBackground(command string) string {
	unquoted := terminalQuotes.ReplaceAllString(command, "''")
	if shellLevelBackgroundRe.MatchString(unquoted) {
		return "Foreground command uses shell-level background wrappers (nohup/disown/setsid). Re-send WITHOUT the wrapper as terminal(command=\"<cmd>\", background=true, notify_on_complete=true) so Hermes tracks the process, then run readiness checks and tests in separate commands."
	}
	if inlineBackgroundAmpRe.MatchString(unquoted) || trailingBackgroundAmp.MatchString(unquoted) {
		return "Foreground command uses '&' backgrounding. Re-send WITHOUT the '&' as terminal(command=\"<cmd>\", background=true) — add notify_on_complete=true for bounded jobs — then run health checks and tests in follow-up terminal calls."
	}
	normalized := strings.ToLower(strings.Join(strings.Fields(command), " "))
	if strings.Contains(normalized, " --help") || strings.Contains(normalized, " --version") || strings.HasSuffix(normalized, " -h") || strings.HasSuffix(normalized, " -v") {
		return ""
	}
	if startsLongLivedServer(unquoted) {
		return "This foreground command appears to start a long-lived server/watch process. Run it with background=true, verify readiness (health endpoint/log signal), then execute tests in a separate command."
	}
	return ""
}

func launchBackground(command, cwd string, env Env, extra []string, o terminalOpts) string {
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	shell, args := terminalShell("set +m; " + command)
	// The upstream local registry runs an interactive login shell, but
	// disables job control so the entire tree remains in one process group.
	if args[0] == "-lc" {
		args[0] = "-lic"
	}
	extra = append(extra, "PYTHONUNBUFFERED=1")
	ctx := context.Background()
	cmd := proc.Cmd{
		Argv: append([]string{shell}, args...), Dir: cwd, Setsid: true, Env: mergeTermEnv(extra),
		PTY: o.pty, Rows: 30, Cols: 120,
	}
	res := map[string]any{"output": "Background process started", "exit_code": 0, "error": nil}
	normalized := strings.ToLower(strings.Join(strings.Fields(command), " "))
	if o.pty && strings.HasPrefix(normalized, "gh auth login") && strings.Contains(normalized, "--with-token") {
		cmd.PTY = false
		res["pty_note"] = ptyDisabledReason
	}
	if o.persist {
		res["persist_on_release"] = true
	}
	if o.auto {
		res["auto_backgrounded"] = autoBackgroundNote
	} else if !o.notify && len(o.patterns) == 0 {
		res["hint"] = silentBackgroundHint
	}
	hasGH := strings.Contains(command, "gh pr view") || strings.Contains(command, "gh pr checks")
	hasJQ := strings.Contains(command, " jq ") || strings.Contains(command, "| jq") || strings.Contains(command, "$(jq")
	if hasGH && hasJQ || strings.Contains(command, "statusCheckRollup") {
		hint, _ := res["hint"].(string)
		res["hint"] = strings.TrimPrefix(hint+"\n\n"+homebrewPollerHint, "\n\n")
	}

	state := env.state()
	state.mu.Lock()
	finite, child, parent := state.processFinite, state.processParent != nil, state.parentOwner
	state.mu.Unlock()
	if finite && (o.notify || len(o.patterns) > 0) {
		res["notify_on_complete"], res["notify_unsupported"] = false, asyncUnsupportedNote
		o.notify, o.patterns = false, nil
		if o.heartbeat > 0 {
			res["heartbeat_ignored"] = "heartbeat needs notify=true delivery, which this session cannot receive"
			o.heartbeat = 0
		}
	}
	if o.notify {
		res["notify_on_complete"] = true
		if len(o.patterns) > 0 {
			o.patterns = nil
			res["watch_patterns_ignored"] = "watch_patterns ignored because notify_on_complete=True; these two flags produce duplicate notifications when combined"
		}
		if child {
			res["notify_on_complete"], res["subagent_note"] = false, subagentNotifyNote
			o.heartbeat = 0
		} else if o.heartbeat > 0 {
			res["heartbeat_seconds"] = o.heartbeat
		}
	}
	if len(o.patterns) > 0 {
		res["watch_patterns"] = o.patterns
	}
	if o.promote {
		note := promotedNote
		if !o.notify || child {
			note = promotedPollOnly
		}
		res["promoted_from_foreground"] = fmt.Sprintf(note, o.timeout, o.cap)
	}

	p := &bgProc{
		ID: newProcID(), Command: command, Cwd: cwd, owner: env.TaskID, home: env.HermesHome,
		started: time.Now(), done: make(chan struct{}), persist: o.persist, notify: o.notify, patterns: o.patterns,
	}
	if p.home != "" && p.owner != "" {
		binding := processBindingValue(p.home, p.ID, p.owner, parent)
		extra = append(extra, binding)
		// macOS hides the environment of platform binaries such as /bin/bash.
		// Preserve the same non-secret binding in the shell script's prefix.
		if runtime.GOOS == "darwin" {
			cmd.Argv[2] = ": " + binding + "; " + cmd.Argv[2]
		}
		cmd.Env = mergeTermEnv(extra)
	}
	if cmd.PTY {
		cmd.Env = defaultPagers(cmd.Env)
		p.queries = &ptyQueries{}
	}
	// Giving os/exec the same writer for both streams merges them at the
	// source and drains the final bytes before Wait publishes a receipt.
	p.mu.Lock()
	pr, err := proc.StartWithOutput(ctx, cmd, p, p)
	if err != nil && cmd.PTY {
		p.ptyFallback = fmt.Sprintf("the PTY spawn failed (%s)", err)
		p.queries = nil
		cmd.PTY, cmd.Env = false, mergeTermEnv(extra)
		pr, err = proc.StartWithOutput(ctx, cmd, p, p)
	}
	if err != nil {
		p.mu.Unlock()
		return officialJSON(map[string]any{"output": "", "exit_code": -1, "error": redact.Force("Failed to start background process: " + err.Error())})
	}
	p.proc, p.pid = pr, pr.Pid
	if p.home != "" && p.owner != "" {
		p.birth, _ = proc.ProcessStartTime(p.pid)
		p.checkpoint(false)
	}
	p.mu.Unlock()
	state.registerProc(p)
	res["session_id"], res["pid"] = p.ID, p.pid
	go p.reap()
	if o.heartbeat > 0 {
		go p.heartbeats(time.Duration(o.heartbeat) * time.Second)
	}
	return officialJSON(res)
}

func defaultPagers(env []string) []string {
	for _, name := range []string{"GIT_PAGER=", "PAGER="} {
		found := false
		for _, kv := range env {
			if strings.HasPrefix(kv, name) {
				found = true
				break
			}
		}
		if !found {
			env = append(env, name+"cat")
		}
	}
	return env
}

// Model-visible wording from v0.23.6 tools/terminal_tool{,_background}.py.
const (
	ptyDisabledReason = "PTY disabled for this command because it expects piped stdin/EOF (for example gh auth login " +
		"--with-token). For local background processes, call process_manage(action='close') after writing so " +
		"it receives EOF."
	autoBackgroundNote = "Ran in the background (the trailing & was converted to background=true; Hermes tracks the process). " +
		"Do NOT re-run it. Use process_manage (poll/log/wait/kill, session_id above) to check it."
	silentBackgroundHint = "background=true without notify_on_complete=true means this process runs SILENTLY — you will not be " +
		"told when it exits. If this is a bounded task (test suite, build, CI poller, deploy, anything with a " +
		"defined end), you almost certainly wanted notify_on_complete=true so the system pings you on exit. " +
		"Re-launch with notify_on_complete=true, or call process_manage(action='poll') / " +
		"process_manage(action='wait') yourself to learn the outcome. Only ignore this hint for genuine " +
		"long-lived processes that never exit (servers, watchers, daemons)."
	homebrewPollerHint = "This looks like a homebrewed CI poller built from `gh pr view --json statusCheckRollup` and/or `gh " +
		"pr checks | jq`. That shape has burned us repeatedly in hermes-agent dev work (PRs #31329, #31448, " +
		"#31695, #31709, #31745, #32264, #33131) — stdout buffering kills output capture, jq null-key edge " +
		"cases silently exit the loop, conclusion-vs-status field confusion exits early with bogus all-green " +
		"verdicts, TTY-only summary banners never appear when piped. Use the canonical snippets in the " +
		"green-ci-policy skill instead: the exit-code-driven `gh pr checks $PR >/dev/null` (rc 0 = green, 8 = " +
		"pending, else fail) for exit-on-first-fail behavior, or the column-2 awk-on-tabs poller (`awk -F\"\\t\" " +
		"\"$2==\\\"pending\\\"\"`) for sharded matrices. Load skill_view(name='github/hermes-agent-dev', " +
		"file_path='references/green-ci-policy.md') for the verbatim snippets. If you must roll a custom loop " +
		"with rich structured output, write each tick to a known file (`tee -a $TMPDIR/ci.log`) and rely on " +
		"`process_manage(action='log')` to read THAT file — do not rely on background-process stdout capture " +
		"for line-buffered shell loops."
	asyncUnsupportedNote = "notify_on_complete / watch_patterns are not available in this session — it cannot receive an async " +
		"completion after the turn ends (a one-shot runner such as `hermes -z`, a /bg background task, a cron " +
		"job, a Kanban worker, a hosted agent, or a stateless HTTP endpoint). The process is running in the " +
		"background; retrieve its result with process_manage(action='poll') or process_manage(action='wait')."
	subagentNotifyNote = "You are a subagent: this process's completion notice will NOT reach your parent, and the process is " +
		"killed when you finish. Before you finish, either wait for it (process_manage wait), kill it, or " +
		"hand it to your parent with process_manage(action='handoff', session_id=..., data='<purpose>') so " +
		"the parent receives its completion. For CI watchers prefer returning the fact (PR number, SHA) and " +
		"letting the parent watch."
	promotedNote = "Requested foreground timeout %ds exceeds the %ds cap, so this command was started as a tracked " +
		"background process with notify_on_complete=true instead of being refused. Do NOT re-run it. Its " +
		"completion (exit code + output tail) arrives as a notification; poll with " +
		"process_manage(action=\"poll\", session_id=...) if you need it sooner."
	promotedPollOnly = "Requested foreground timeout %ds exceeds the %ds cap, so this command was started as a tracked " +
		"background process instead of being refused. Do NOT re-run it. This session cannot receive " +
		"completion notifications, so poll it with process_manage(action=\"poll\", session_id=...) until it " +
		"exits."
	pollStopNote = "The process is still running and has printed nothing new since your last check. Hermes has turned on " +
		"notify_on_complete for it: when it exits, a message with its exit code and final output starts a new " +
		"turn automatically, even after you end this turn. Do NOT call process_manage wait or poll on %s " +
		"again, and do not sleep or loop to wait for it. If you have other work, do it now; otherwise end " +
		"your turn with a one-line status and report the result when the completion message arrives."
)
