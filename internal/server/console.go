package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/syntrofic/hermes-agent-go/internal/console"
)

const consolePrompt = "hermes> "

type consoleFrame map[string]any
type consoleInput struct {
	Type, Command, Line string
	problem             string
}

// handleConsole serializes writes, confirmation and history on one connection.
// Input remains responsive during a long command. Cancellation waits for the
// worker to stop before returning the prompt to the client.
func (s *Server) handleConsole(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", 405)
		return
	}
	if code := s.wsUpgradeReject(r); code != 0 {
		s.wsReject(w, r, code)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(256 << 10)
	ctx, stop := context.WithCancel(r.Context())
	defer stop()
	if s.serveCtx != nil {
		undo := context.AfterFunc(s.serveCtx, stop)
		defer undo()
	}
	send := func(frame consoleFrame) {
		writeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if wsjson.Write(writeCtx, conn, frame) != nil {
			stop()
		}
	}
	prompt := func(f consoleFrame) { f["prompt"] = consolePrompt; send(f) }
	problem := func(msg string) { prompt(consoleFrame{"type": "error", "message": msg}) }
	profile := strings.TrimSpace(r.URL.Query().Get("profile"))
	if profile == "" {
		profile = "current"
	}
	scope, code, detail := resolveDashboardProfile(profile, false)
	if code != 0 {
		msg := "Unknown profile"
		if m, ok := detail.(map[string]string); ok {
			msg = m["detail"]
		}
		send(consoleFrame{"type": "error", "message": msg, "prompt": ""})
		_ = conn.Close(4400, "Invalid profile")
		return
	}
	engine := console.Engine{Home: scope.Home, Run: s.runConsole, Limit: 50000}
	prompt(consoleFrame{"type": "ready", "profile": profile})
	incoming := make(chan consoleInput)
	go func() {
		defer stop()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var frame consoleInput
			if !utf8.Valid(data) {
				frame.problem = "Console frames must be UTF-8 JSON."
			} else if !strings.HasPrefix(strings.TrimSpace(string(data)), "{") || json.Unmarshal(data, &frame) != nil {
				frame.problem = "Console frames must be JSON objects."
			}
			select {
			case incoming <- frame:
			case <-ctx.Done():
				return
			}
		}
	}()
	var done chan console.Result
	var cancel context.CancelFunc
	id := 0
	pending := ""
	start := func(line string, confirmed bool) {
		id++
		var task context.Context
		task, cancel = context.WithTimeout(ctx, time.Minute)
		ch := make(chan console.Result, 1)
		done = ch
		go func() {
			result := engine.Execute(task, line, confirmed)
			if errors.Is(task.Err(), context.DeadlineExceeded) {
				result = console.Result{Status: "timeout", Output: "Command timed out. Hermes Console returned to the prompt.", Command: line}
			}
			ch <- result
		}()
	}
	abort := func() {
		if done != nil {
			cancel()
			<-done
			done = nil
		}
	}
	defer abort()
	for {
		select {
		case <-ctx.Done():
			return
		case result := <-done:
			cancel()
			done = nil
			pending = ""
			end := consoleFrame{"type": "complete", "id": id, "command": result.Command, "status": result.Status, "prompt": consolePrompt}
			switch result.Status {
			case "ok":
				if result.Output != "" {
					send(consoleFrame{"type": "output", "id": id, "command": result.Command, "stream": "stdout", "data": result.Output})
				}
			case "timeout", "error":
				send(consoleFrame{"type": "error", "id": id, "command": result.Command, "message": result.Output})
			case "confirm_required":
				pending = result.Command
				prompt(consoleFrame{"type": "confirm_required", "id": id, "command": pending, "message": result.Confirmation})
			case "clear":
				send(consoleFrame{"type": "clear", "id": id})
			case "exit":
				end["prompt"] = ""
			}
			send(end)
			if result.Status == "exit" {
				_ = conn.Close(websocket.StatusNormalClosure, "")
				return
			}
		case msg := <-incoming:
			if msg.problem != "" {
				problem(msg.problem)
				continue
			}
			kind := strings.ToLower(strings.TrimSpace(msg.Type))
			if kind == "ping" {
				prompt(consoleFrame{"type": "pong"})
				continue
			}
			if kind == "cancel" {
				state := "idle"
				if done != nil || pending != "" {
					abort()
					pending = ""
					state = "cancelled"
				}
				prompt(consoleFrame{"type": "complete", "status": state})
				continue
			}
			if done != nil {
				problem("A console command is already running.")
				continue
			}
			switch kind {
			case "confirm":
				if pending == "" {
					problem("No command is waiting for confirmation.")
					continue
				}
				if msg.Command != "" && strings.TrimSpace(msg.Command) != pending {
					problem("Confirmation does not match the pending command.")
					continue
				}
				start(pending, true)
				pending = ""
			case "input", "command":
				line := msg.Line
				if line == "" {
					line = msg.Command
				}
				line = strings.TrimSpace(line)
				if line == "" {
					prompt(consoleFrame{"type": "complete", "status": "ok"})
					continue
				}
				if pending != "" {
					problem("Confirm or cancel the pending command before running another one.")
					continue
				}
				start(line, false)
			default:
				if kind == "" {
					kind = "?"
				}
				problem("Unsupported console frame: " + kind)
			}
		}
	}
}
