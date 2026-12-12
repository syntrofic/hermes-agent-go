package tools

import (
	"fmt"
	"strconv"
	"sync"
	"time"
)

// processWatchLimiter is shared by all local processes. Only aggregate
// counts cross session boundaries, never the command or matched text.
type processWatchLimiter struct {
	mu               sync.Mutex
	window, until    time.Time
	hits, suppressed int
}

var processWatches processWatchLimiter

func (l *processWatchLimiter) admit(now time.Time, p *bgProc) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Before(l.until) {
		l.suppressed++
		return false
	}
	if l.suppressed != 0 {
		p.events = append(p.events, map[string]any{"type": "watch_overflow_released", "suppressed": l.suppressed,
			"message": fmt.Sprintf("Watch-pattern notifications resumed. %d match event(s) were suppressed during the flood.", l.suppressed)})
		l.suppressed, l.hits, l.window = 0, 0, now
	}
	if now.Sub(l.window) >= 10*time.Second {
		l.hits, l.window = 0, now
	}
	if l.hits < 15 {
		l.hits++
		return true
	}
	l.until, l.suppressed = now.Add(30*time.Second), 1
	p.events = append(p.events, map[string]any{"type": "watch_overflow_tripped",
		"message": "Watch-pattern overflow: >15 notifications in 10s across all processes. Suppressing further watch_match events for 30s."})
	return false
}

func processAge(seconds int) string {
	if seconds < 60 {
		return strconv.Itoa(max(0, seconds)) + "s"
	}
	m, s := seconds/60, seconds%60
	if m < 60 {
		if s > 0 {
			return fmt.Sprintf("%dm%ds", m, s)
		}
		return strconv.Itoa(m) + "m"
	}
	if m%60 > 0 {
		return fmt.Sprintf("%dh%dm", m/60, m%60)
	}
	return strconv.Itoa(m/60) + "h"
}

// Match agent/completion_notices/rendering.py's model-facing messages.
func formatProcessNotification(evt map[string]any) string {
	sid, cmd := argString(evt, "session_id", "unknown"), argString(evt, "command", "unknown")
	out := argString(evt, "output", "")
	attr := ""
	if note := argString(evt, "handoff_note", ""); note != "" {
		attr = "Handed off to you by a subagent before it finished. Purpose: " + note + "\n"
	}
	switch evt["type"] {
	case "watch_disabled", "watch_overflow_tripped", "watch_overflow_released":
		return "[IMPORTANT: " + argString(evt, "message", "") + "]"
	case "heartbeat":
		if omitted := argInt(evt, "omitted", 0); omitted > 0 {
			out = fmt.Sprintf("...(%d earlier characters omitted)\n%s", omitted, out)
		}
		return fmt.Sprintf("[Background process %s heartbeat #%v — still running after %s (next in %vs when there is new output; you will also be told when it exits).\n%sCommand: %s\nOutput since last heartbeat:\n%s]", sid, evt["seq"], processAge(argInt(evt, "elapsed", 0)), evt["interval"], attr, cmd, out)
	case "watch_match":
		if n := argInt(evt, "suppressed", 0); n > 0 {
			out += fmt.Sprintf("\n(%d earlier matches were suppressed by rate limit)", n)
		}
		return fmt.Sprintf("[IMPORTANT: Background process %s matched watch pattern \"%s\".\n%sCommand: %s\nMatched output:\n%s]", sid, argString(evt, "pattern", "?"), attr, cmd, out)
	}
	exit := "?"
	if v, ok := evt["exit_code"]; ok {
		exit = fmt.Sprint(v)
	}
	signal := ""
	if exit == "-15" || exit == "143" {
		signal = ", SIGTERM"
	}
	status := "exited"
	switch evt["completion_reason"] {
	case "lost":
		status = "marked lost because the process backend disappeared"
	case "killed":
		source := argString(evt, "termination_source", "")
		if source == "" {
			source = "Hermes"
		}
		status = "terminated by " + source
	default:
		if exit == "0" {
			status = "completed normally"
		}
	}
	if chars := []rune(out); attr != "" && len(chars) > 600 {
		out = "...(output trimmed — subagent-owned process; see the delegation's live transcript for full output)\n" + string(chars[len(chars)-600:])
	} else if n := argInt(evt, "output_cut", 0); n > 0 {
		out = fmt.Sprintf("...(first %d characters cut — process(action=\"log\", session_id=\"%s\") has the full output)\n%s", n, sid, out)
	}
	return fmt.Sprintf("[IMPORTANT: Background process %s %s (exit code %s%s).\n%sCommand: %s\nOutput:\n%s]", sid, status, exit, signal, attr, cmd, out)
}
