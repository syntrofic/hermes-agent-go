package tools

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// NewFiniteSessionState disables promises of asynchronous delivery for
// one-shot callers, whose only way to retrieve results is poll/log/wait.
func NewFiniteSessionState() *SessionState {
	s := NewSessionState()
	s.processFinite = true
	return s
}

// ChildProcessEnv creates an isolated owner. Only the runner can supply
// this parent link; passing a task ID in model arguments cannot create one.
func (e Env) ChildProcessEnv() Env {
	state := NewSessionState()
	state.processParent = e.State
	state.parentOwner = e.TaskID
	e.TaskID = "subagent_" + strings.TrimPrefix(newProcID(), "proc_")
	e.State = state
	return e
}

func (s *SessionState) handoff(env Env, sid, note string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	parent := s.processParent
	if parent == nil {
		return processError("handoff is only available to a running subagent with a live parent; you are not one.")
	}
	if s.parentOwner == "" {
		return processError("parent has no process owner id yet; retry after the parent's turn has started.")
	}
	if s.handoffs >= 3 {
		return processError("handoff cap reached (3 per subagent); wait on or kill the rest yourself.")
	}
	if note == "" {
		return processError("handoff requires `data`: one sentence saying what the process is for and what the parent should do with its result.")
	}
	fail := func() map[string]any {
		return processError(fmt.Sprintf("cannot hand off %s: not a running process you own (already exited? read its result with poll/log and report it instead).", sid))
	}
	prefix := processPrefix(sid)
	if prefix == "" {
		return fail()
	}
	var p *bgProc
	for id, candidate := range s.procs {
		if strings.HasPrefix(id, prefix) {
			if p != nil {
				return fail()
			}
			p = candidate
		}
	}
	if p == nil {
		return fail()
	}
	// Lock order is child -> parent -> process. Reaping never needs the
	// session locks, and transfer cannot race child teardown or publication.
	parent.mu.Lock()
	defer parent.mu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.exit != nil || p.owner != env.TaskID || p.reason != "" {
		return fail()
	}
	if parent.procs == nil {
		parent.procs = map[string]*bgProc{}
	}
	delete(s.procs, p.ID)
	parent.procs[p.ID] = p
	p.owner, p.handoffNote, p.notify = s.parentOwner, note, true
	p.checkpoint(false)
	s.handoffs++
	return redactProcess(map[string]any{"status": "handed_off", "session_id": p.ID, "command": p.Command,
		"note": "Your parent now owns this process and will receive its completion; you will not. Mention the handoff in your final answer."})
}

// ReleaseProcesses settles untransferred subagent processes and local
// background processes that were not explicitly marked persist_on_release.
func (s *SessionState) ReleaseProcesses() {
	s.mu.Lock()
	child := s.processParent != nil
	s.processParent = nil
	var jobs []*bgProc
	for _, p := range s.procs {
		if child || !p.persist {
			jobs = append(jobs, p)
		}
	}
	s.mu.Unlock()
	var wg sync.WaitGroup
	for _, p := range jobs {
		wg.Go(func() { p.kill("agent_close") })
	}
	wg.Wait()
}

// ProcessNotifications drains a session's unread notifications. Consumption
// is atomic with wait/log/acknowledge so a handled exit is not sent twice.
func (s *SessionState) ProcessNotifications() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.processParent != nil {
		return nil
	}
	var notices []string
	for id, p := range s.procs {
		p.mu.Lock()
		if p.exit != nil && p.notify && !p.consumed {
			event := map[string]any{"type": "completion"}
			p.exitFields(event)
			p.completionOutput(event)
			if p.handoffNote != "" {
				event["handoff_note"] = p.handoffNote
			}
			p.events = append(p.events, event)
			p.consumed = true
		}
		for _, event := range p.events {
			event["session_id"], event["command"] = id, p.Command
			notices = append(notices, formatProcessNotification(redactProcess(event)))
		}
		p.events = nil
		if !p.finished.IsZero() && time.Since(p.finished) > 30*time.Minute {
			delete(s.procs, id)
		}
		p.mu.Unlock()
	}
	return notices
}
