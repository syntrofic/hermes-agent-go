package tools

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

type bgProc struct {
	mu      sync.Mutex
	ID      string
	Command string
	Cwd     string
	cmd     *exec.Cmd
	stdout  *bytes.Buffer
	stderr  *bytes.Buffer
	readOff int
	done    chan struct{}
	exit    *int
	err     error
}

func newProcID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "proc_" + hex.EncodeToString(b[:])
}

func (s *SessionState) registerProc(p *bgProc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.procs == nil {
		s.procs = map[string]*bgProc{}
	}
	s.procs[p.ID] = p
}

func (s *SessionState) findProc(prefix string) *bgProc {
	if s == nil || prefix == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.procs[prefix]; ok {
		return p
	}
	var found *bgProc
	for id, p := range s.procs {
		if strings.HasPrefix(id, prefix) || strings.Contains(id, prefix) {
			if found != nil {
				return nil // ambiguous
			}
			found = p
		}
	}
	return found
}

func (s *SessionState) listProcs() []*bgProc {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*bgProc, 0, len(s.procs))
	for _, p := range s.procs {
		out = append(out, p)
	}
	return out
}

func (p *bgProc) snapshot(consume bool) (output string, exit any, status string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	all := mergeOut(p.stdout.Bytes(), p.stderr.Bytes())
	if consume {
		if p.readOff <= len(all) {
			output = all[p.readOff:]
			p.readOff = len(all)
		}
	} else {
		output = all
	}
	if p.exit != nil {
		exit = *p.exit
		status = "exited"
	} else {
		status = "running"
	}
	return output, exit, status
}

func (p *bgProc) kill() {
	p.mu.Lock()
	cmd := p.cmd
	p.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Process.Kill()
	}
	select {
	case <-p.done:
	case <-time.After(2 * time.Second):
	}
}

func startBackground(command, cwd string, env Env, extraEnv []string) (*bgProc, error) {
	script := command
	shell, args := terminalShell(script)
	c := exec.Command(shell, args...)
	c.Dir = cwd
	c.Env = mergeTermEnv(extraEnv)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	p := &bgProc{
		ID:      newProcID(),
		Command: command,
		Cwd:     cwd,
		cmd:     c,
		stdout:  &bytes.Buffer{},
		stderr:  &bytes.Buffer{},
		done:    make(chan struct{}),
	}
	c.Stdout = p.stdout
	c.Stderr = p.stderr
	if err := c.Start(); err != nil {
		return nil, err
	}
	go func() {
		err := c.Wait()
		code := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			} else {
				code = 1
			}
		}
		p.mu.Lock()
		p.exit = &code
		p.err = err
		p.mu.Unlock()
		close(p.done)
	}()
	env.state().registerProc(p)
	return p, nil
}

// ProcessManage implements official list/poll/log/wait/kill. write/submit/close/handoff
// are explicit not-implemented (no stdin channel this slice).
func ProcessManage(args map[string]any, env Env) string {
	action := strings.TrimSpace(argString(args, "action", ""))
	sid := ""
	if args["session_id"] != nil {
		sid = strings.TrimSpace(fmt.Sprint(args["session_id"]))
	}
	st := env.state()
	switch action {
	case "":
		return officialJSON(map[string]any{"error": "action is required"})
	case "list":
		var procs []map[string]any
		for _, p := range st.listProcs() {
			_, exit, status := p.snapshot(false)
			procs = append(procs, map[string]any{
				"session_id": p.ID, "command": p.Command, "cwd": p.Cwd, "status": status, "exit_code": exit,
			})
		}
		if procs == nil {
			procs = []map[string]any{}
		}
		return officialJSON(map[string]any{"processes": procs})
	case "write", "submit", "close", "handoff":
		return officialJSON(map[string]any{"error": "process_manage action '" + action + "' is not implemented yet in hermes-agent-go."})
	case "poll", "log", "wait", "kill":
		if sid == "" {
			return officialJSON(map[string]any{"error": "session_id is required for " + action})
		}
		p := st.findProc(sid)
		if p == nil {
			return officialJSON(map[string]any{"error": "process not found: " + sid, "session_id": sid})
		}
		switch action {
		case "poll":
			out, exit, status := p.snapshot(true)
			out, trunc := capOutput(out)
			res := map[string]any{"session_id": p.ID, "status": status, "output": out, "exit_code": exit}
			if trunc {
				res["truncated"] = true
			}
			return officialJSON(res)
		case "log":
			out, exit, status := p.snapshot(false)
			out, trunc := capOutput(out)
			res := map[string]any{"session_id": p.ID, "status": status, "output": out, "exit_code": exit}
			if trunc {
				res["truncated"] = true
			}
			return officialJSON(res)
		case "wait":
			timeout := argInt(args, "timeout", 30)
			if timeout <= 0 {
				timeout = 30
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
			defer cancel()
			select {
			case <-p.done:
			case <-ctx.Done():
				out, exit, status := p.snapshot(false)
				out, trunc := capOutput(out)
				res := map[string]any{"session_id": p.ID, "status": status, "output": out, "exit_code": exit, "error": "wait timed out"}
				if trunc {
					res["truncated"] = true
				}
				return officialJSON(res)
			}
			out, exit, status := p.snapshot(false)
			out, trunc := capOutput(out)
			res := map[string]any{"session_id": p.ID, "status": status, "output": out, "exit_code": exit}
			if trunc {
				res["truncated"] = true
			}
			return officialJSON(res)
		case "kill":
			p.kill()
			out, exit, status := p.snapshot(false)
			if exit == nil {
				// force an exited view
				code := 137
				exit = code
				status = "killed"
			}
			return officialJSON(map[string]any{"session_id": p.ID, "status": status, "output": out, "exit_code": exit})
		}
	default:
		return officialJSON(map[string]any{"error": "Unknown process action: " + action + ". Use: list, poll, log, wait, kill, write, submit, close, handoff"})
	}
	return officialJSON(map[string]any{"error": "Unknown process action: " + action})
}
