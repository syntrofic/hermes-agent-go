package tools

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

const maxProcessChars = 200_000

type bgProc struct {
	mu                           sync.Mutex
	inputMu                      sync.Mutex
	ID, Command, Cwd             string
	proc                         *proc.Process
	pid                          int
	birth                        uint64
	recovered                    *processCheckpoint
	owner, home, handoffNote     string
	started, finished            time.Time
	done                         chan struct{}
	exit                         *int
	reason, source               string
	persist, notify, consumed    bool
	queries                      *ptyQueries
	ptyFallback                  string
	inputLine                    string
	output                       []rune
	incomplete                   []byte
	total, pollTotal, quietPolls int
	patterns                     []string
	watch                        watchRate
	events                       []map[string]any
}

func newProcID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "proc_" + hex.EncodeToString(b[:])
}

// Reap only after os/exec has drained the merged output. Waiters see the
// final bytes, terminal status and durable receipt as a single transition.
func (p *bgProc) reap() {
	code, err := p.proc.Wait()
	if err != nil && code == 0 {
		code = 1
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.queries != nil {
		p.incomplete = append(p.incomplete, p.queries.pending...)
	}
	p.appendText(string(p.incomplete))
	p.incomplete = nil
	if p.reason == "" {
		p.reason = "exited"
	}
	if p.reason == "killed" {
		code = -15
	}
	p.exit = &code
	p.finished = time.Now()
	p.saveReceipt()
	p.checkpoint(true)
	close(p.done)
}

func (p *bgProc) kill(source string) map[string]any {
	if p.recovered != nil {
		return p.killRecovered(source)
	}
	p.mu.Lock()
	if source != "process.stop" {
		p.consumed = true
	}
	if p.exit != nil {
		defer p.mu.Unlock()
		return p.exitSnapshot("already_exited")
	}
	p.reason, p.source = "killed", source
	pr := p.proc
	p.mu.Unlock()
	pr.KillTree()
	select {
	case <-p.done:
		p.mu.Lock()
		defer p.mu.Unlock()
		res := map[string]any{"status": "killed", "session_id": p.ID, "completion_reason": p.reason, "termination_source": p.source}
		p.completionOutput(res)
		return res
	case <-time.After(2 * time.Second):
		p.mu.Lock()
		if p.exit == nil {
			p.reason, p.source = "", ""
		}
		p.mu.Unlock()
		return map[string]any{"status": "error", "session_id": p.ID, "process_running": true, "error": "Kill incomplete: session running"}
	}
}

func processError(msg string) map[string]any { return map[string]any{"error": msg} }
func notFoundProcess(sid string) map[string]any {
	return map[string]any{"status": "not_found", "error": "No process with ID " + sid}
}

// ProcessManage resolves a prefix and checks ownership before disclosing
// anything about the job or interacting with its PTY.
func ProcessManage(args map[string]any, env Env) string {
	action := argString(args, "action", "")
	sid := argString(args, "session_id", "")
	st := env.state()
	switch action {
	case "list":
		var rows []map[string]any
		for _, p := range st.listProcs(env) {
			rows = append(rows, redactProcess(p.listEntry()))
		}
		if rows == nil {
			rows = []map[string]any{}
		}
		return officialJSON(map[string]any{"processes": rows})
	case "poll", "log", "wait", "kill", "write", "submit", "close", "handoff":
		if sid == "" {
			return officialJSON(processError("session_id is required for " + action))
		}
	default:
		return officialJSON(processError("Unknown process action: " + action + ". Use: list, poll, log, wait, kill, write, submit, close, handoff"))
	}
	if action == "handoff" {
		return officialJSON(st.handoff(env, sid, strings.TrimSpace(argString(args, "data", ""))))
	}
	p := st.findProc(env, sid)
	if p == nil {
		return officialJSON(notFoundProcess(sid))
	}
	st.mu.Lock()
	auto := !st.processFinite && st.processParent == nil
	st.mu.Unlock()
	var res map[string]any
	switch action {
	case "write", "submit", "close":
		return officialJSON(p.stdin(action, argString(args, "data", ""), env))
	case "kill":
		res = p.kill("process.kill")
	case "wait":
		res = p.wait(args, auto)
	case "poll":
		res = p.poll(args["acknowledge"] == true, auto)
	case "log":
		res = p.log(args)
	}
	return officialJSON(redactProcess(res))
}

func redactProcess(result map[string]any) map[string]any {
	for _, key := range []string{"command", "output", "output_preview", "handoff_note", "pattern"} {
		if v, ok := result[key].(string); ok {
			result[key] = redact.SensitiveText(v, redact.Options{CodeFile: key == "command"})
		}
	}
	return result
}

func (p *bgProc) status() string {
	if p.exit != nil {
		return "exited"
	}
	return "running"
}

func (p *bgProc) listEntry() map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.listEntryLocked()
}

func (p *bgProc) listEntryLocked() map[string]any {
	command := []rune(p.Command)
	res := map[string]any{
		"session_id": p.ID, "command": string(command[:min(len(command), 200)]), "cwd": p.Cwd,
		"pid": p.pid, "owner_task_id": p.owner, "started_at": p.started.Local().Format("2006-01-02T15:04:05"),
		"uptime_seconds": int(time.Since(p.started).Seconds()), "status": p.status(),
		"output_preview": string(p.output[max(len(p.output)-200, 0):]),
	}
	if p.pid == 0 {
		res["pid"] = nil
	}
	if p.persist {
		res["persist_on_release"] = true
	}
	if p.recovered != nil {
		res["detached"] = true
	}
	if p.notify {
		res["notify_on_complete"] = true
	}
	if len(p.patterns) != 0 {
		res["watch_patterns"], res["watch_hit"] = p.patterns, p.watch.hits > 0
	}
	if p.exit != nil {
		res["exit_code"], res["completion_reason"] = *p.exit, p.reason
		res["exited_at"] = float64(p.finished.UnixNano()) / 1e9
	}
	return res
}

func (p *bgProc) tail(n int) string {
	return stripProcessANSI(string(p.output[max(len(p.output)-n, 0):]))
}

func (p *bgProc) completionOutput(result map[string]any) {
	result["output"] = p.tail(2000)
	if n := len(p.output) - 2000; n > 0 {
		result["output_cut"] = n
	}
}

func (p *bgProc) exitFields(result map[string]any) {
	result["exit_code"], result["completion_reason"], result["termination_source"] = *p.exit, p.reason, p.source
}

func (p *bgProc) exitSnapshot(status string) map[string]any {
	res := map[string]any{"status": status, "command": p.Command}
	p.exitFields(res)
	p.completionOutput(res)
	return res
}

func (p *bgProc) poll(ack, auto bool) map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	res := map[string]any{
		"session_id": p.ID, "command": p.Command, "status": p.status(), "pid": p.pid,
		"uptime_seconds": int(time.Since(p.started).Seconds()), "output_preview": p.tail(1000),
	}
	if p.pid == 0 {
		res["pid"] = nil
	}
	if p.exit != nil {
		p.exitFields(res)
		if ack {
			p.consumed = true
		}
	} else if p.recovered != nil {
		res["detached"], res["note"] = true, "Process recovered after restart -- output history unavailable"
	} else if auto {
		p.waitPolicy(res, "note", "")
	}
	return res
}

// The default is the last limit lines. An explicit offset=0 asks for
// the head. Negative offsets and stops follow Python slice semantics.
func (p *bgProc) log(args map[string]any) map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.quietPolls, p.pollTotal = 0, 0
	lines := processLines(stripProcessANSI(string(p.output)))
	n := len(lines)
	limit := argInt(args, "limit", 200)
	start, end := max(0, n-limit), n
	if args["offset"] != nil || limit <= 0 {
		offset := argInt(args, "offset", 0)
		index := func(i int) int {
			if i < 0 {
				i += n
			}
			return min(n, max(0, i))
		}
		start = index(offset)
		end = max(start, index(offset+limit))
	}
	if p.exit != nil && (n == 0 || (end > start && end == n)) {
		p.consumed = true
	}
	return map[string]any{"session_id": p.ID, "command": p.Command, "status": p.status(),
		"output": strings.Join(lines[start:end], "\n"), "total_lines": n, "showing": fmt.Sprintf("%d lines", end-start)}
}

func (p *bgProc) wait(args map[string]any, auto bool) map[string]any {
	capSeconds := timeoutEnv("TERMINAL_TIMEOUT", defaultTerminalTimeout)
	timeout := argInt(args, "timeout", capSeconds)
	if timeout <= 0 {
		return map[string]any{"status": "error", "error": fmt.Sprintf("timeout must be positive (got %d)", timeout)}
	}
	clamp := ""
	if timeout > capSeconds {
		clamp = fmt.Sprintf("Requested wait of %ds was clamped to configured limit of %ds", timeout, capSeconds)
		timeout = capSeconds
	}
	if p.recovered != nil {
		if res := p.waitRecovered(time.Duration(timeout) * time.Second); res != nil {
			return res
		}
		auto = false
	} else {
		select {
		case <-p.done:
		case <-time.After(time.Duration(timeout) * time.Second):
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.exit != nil {
		p.consumed = true
		res := p.exitSnapshot("exited")
		if clamp != "" {
			res["timeout_note"] = clamp
		}
		return res
	}
	if clamp != "" {
		clamp += ". "
	}
	note := fmt.Sprintf("Wait window of %ds elapsed — the process is still running. This is not an error. Uptime: %ds.", timeout, int(time.Since(p.started).Seconds()))
	if p.notify {
		note += " notify_on_complete is set: you will be notified on exit — do more work instead of waiting again."
	} else {
		note += " Poll again later or use terminal(background=true, notify_on_complete=true) next time for automatic notification."
	}
	res := map[string]any{"status": "timeout", "command": p.Command, "output": p.tail(1000), "process_running": true, "timeout_note": clamp + note}
	if auto {
		p.waitPolicy(res, "timeout_note", clamp)
	}
	return res
}

func (p *bgProc) waitPolicy(res map[string]any, key, prefix string) {
	if p.total == p.pollTotal {
		p.quietPolls++
	} else {
		p.quietPolls = 0
	}
	p.pollTotal = p.total
	if p.quietPolls < 2 {
		return
	}
	p.notify = true
	res["notify_on_complete"] = true
	res[key] = prefix + fmt.Sprintf(pollStopNote, p.ID)
}

func (p *bgProc) stdin(action, data string, env Env) map[string]any {
	p.inputMu.Lock()
	defer p.inputMu.Unlock()
	p.mu.Lock()
	p.pollTotal, p.quietPolls = 0, 0
	pr, exited := p.proc, p.exit != nil
	p.mu.Unlock()
	if exited {
		msg := "Process has already finished"
		if pr != nil && pr.Stdin == nil {
			msg += ". It was started without stdin (terminal background=true without pty=true), so if it read stdin, it got end-of-file at once. Relaunch it with terminal(background=true, pty=true) to send input."
		}
		return map[string]any{"status": "already_exited", "error": msg}
	}
	if pr == nil {
		return map[string]any{"status": "error", "error": "Process stdin not available: it runs on a non-local terminal backend (or was recovered after a restart), which has no live stdin. Pass input non-interactively instead (arguments, a here-doc, or `printf ... | cmd`)."}
	}
	if pr.Stdin == nil {
		msg := "This process was started without stdin (terminal background=true without pty=true). Relaunch it with terminal(background=true, pty=true) to send input."
		if p.ptyFallback != "" {
			msg = "This process has no stdin: pty=true was requested but " + p.ptyFallback + ", so it runs without stdin. Relaunching with pty=true would not help. Pass input non-interactively instead (arguments, a here-doc, or `printf ... | cmd`)."
		}
		return map[string]any{"status": "error", "error": msg}
	}
	var err error
	if action == "close" {
		msg := "stdin closed"
		if pr.PTY != nil {
			_, err = pr.Stdin.Write([]byte{4})
			msg = "EOF sent"
		} else {
			err = pr.Stdin.Close()
		}
		if err == nil {
			return map[string]any{"status": "ok", "message": msg}
		}
	} else {
		if action == "submit" {
			if pr.PTY != nil {
				data += "\r"
			} else {
				data += "\n"
			}
		}
		// Include pending raw writes when checking the line. An interactive
		// shell must not turn submit into an unguarded terminal call.
		line := p.inputLine + data
		if msg := terminalFloor(line, env); msg != "" {
			return map[string]any{"status": "blocked", "error": msg}
		}
		for _, part := range strings.Split(strings.ReplaceAll(line, "\r", "\n"), "\n") {
			v := detectCommand(part)
			if v.Hardline {
				return map[string]any{"status": "blocked", "error": "Command denied: " + v.Desc + "."}
			}
			if v.Dangerous && !approvalBypassed(env) && !approvedForSession(env, v.Desc) {
				choice, answered := requestApproval(env, v.Desc, "Command flagged as dangerous ("+v.Desc+")", part)
				if !approvalGranted(choice, answered) {
					return map[string]any{"status": "blocked", "error": "Command denied: " + v.Desc + "."}
				}
			}
		}
		_, err = io.WriteString(pr.Stdin, data)
		if err == nil {
			p.inputLine = line[strings.LastIndexAny(line, "\r\n")+1:]
			return map[string]any{"status": "ok", "bytes_written": utf8.RuneCountInString(data)}
		}
	}
	return map[string]any{"status": "error", "error": err.Error()}
}

func (s *SessionState) registerProc(p *bgProc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.procs == nil {
		s.procs = map[string]*bgProc{}
	}
	s.procs[p.ID] = p
}

func (s *SessionState) listProcs(env Env) []*bgProc {
	all := loadManagedProcesses(env, "")
	s.mu.Lock()
	for id, p := range s.procs {
		all[id] = p
	}
	s.mu.Unlock()
	out := make([]*bgProc, 0, len(all))
	for _, p := range all {
		p.mu.Lock()
		allowed := env.TaskID == "" || p.owner == "" || env.TaskID == p.owner
		p.mu.Unlock()
		if allowed {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].started.Before(out[j].started) })
	return out
}

func processPrefix(sid string) string {
	prefix := strings.TrimPrefix(strings.TrimSpace(sid), "proc_")
	if len(prefix) < 4 {
		return ""
	}
	return "proc_" + prefix
}

func (s *SessionState) findProc(env Env, sid string) *bgProc {
	prefix := processPrefix(sid)
	if prefix == "" {
		return nil
	}
	all := loadManagedProcesses(env, prefix)
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, p := range s.procs {
		if strings.HasPrefix(id, prefix) {
			all[id] = p
		}
	}
	if len(all) != 1 {
		return nil
	}
	for _, p := range all {
		p.mu.Lock()
		allowed := env.TaskID == "" || p.owner == "" || env.TaskID == p.owner
		p.mu.Unlock()
		if allowed {
			return p
		}
	}
	return nil
}
