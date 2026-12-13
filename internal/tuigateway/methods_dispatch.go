package tuigateway

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/checkpoints"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
	"github.com/syntrofic/hermes-agent-go/internal/slash"
)

func init() {
	Register("slash.exec", dispatchCommand(true))
	Register("command.dispatch", dispatchCommand(false))
}

func commandOutput(id any, text string, viaSlash bool) any {
	result := map[string]any{"output": text}
	if !viaSlash {
		result["type"] = "exec"
	} else if text == "" {
		result["output"] = "(no output)"
	}
	return OK(id, result)
}

// Only the fixed command from the profile configuration is executable.
// Text following the slash command is never interpolated into the shell.
func quickCommand(c Conn, id any, s liveSession, name string) any {
	cfg, err := config.LoadUser(filepath.Join(s.ProfileHome, "config.yaml"))
	if err != nil || cfg == nil {
		return nil
	}
	quick, _ := cfg.M["quick_commands"].(*pyval.Map)
	if quick == nil {
		return nil
	}
	qc, _ := quick.M[name].(*pyval.Map)
	if qc == nil {
		for _, k := range slices.Sorted(maps.Keys(quick.M)) {
			if slash.NormalizeName(k) == slash.NormalizeName(name) {
				qc, _ = quick.M[k].(*pyval.Map)
				break
			}
		}
	}
	if qc == nil {
		return nil
	}
	switch strOrEmpty(qc.M["type"]) {
	case "alias":
		return OK(id, map[string]any{"type": "alias", "target": strOrEmpty(qc.M["target"])})
	case "exec":
		if c.Authority != nil || c.OwnerCapabilities != nil {
			return Err(id, 4018, "quick command requires a local terminal")
		}
		if filepath.Base(filepath.Dir(s.ProfileHome)) == "profiles" {
			root, profile := filepath.Dir(filepath.Dir(s.ProfileHome)), filepath.Base(s.ProfileHome)
			if data, err := os.ReadFile(filepath.Join(root, "profiles_run_elsewhere", profile+".json")); err == nil {
				var record struct{ Message, Plugin string }
				if json.Unmarshal(data, &record) == nil {
					if record.Plugin == "" {
						record.Plugin = "plugin"
					}
					if record.Message == "" {
						record.Message = "profile " + profile + " runs elsewhere via " + record.Plugin
					}
					return Err(id, 4018, record.Message)
				}
			}
		}
		cmd := strOrEmpty(qc.M["command"])
		env := proc.BuildSubprocessEnv(nil, proc.BuildOptions{})
		env["HERMES_HOME"] = s.ProfileHome
		ctx := context.Background()
		if c.transport != nil {
			ctx = c.transport.ctx
		}
		r := proc.Run(ctx, proc.Cmd{Argv: []string{"/bin/sh", "-c", cmd}, Dir: s.CWD, Env: proc.EnvList(env), Timeout: 30 * time.Second, Grace: time.Second, Drain: time.Second, MaxOutput: 65536})
		if r.TimedOut {
			return Err(id, 4018, "quick command timed out (30s)")
		}
		output := []rune(strings.TrimSpace(string(r.Stdout) + "\n" + string(r.Stderr)))
		text := redact.Force(string(output[:min(len(output), 4000)]))
		if r.Err != nil || r.ExitCode != 0 {
			if text == "" {
				text = fmt.Sprintf("quick command failed with exit code %d", r.ExitCode)
			}
			return Err(id, 4018, text)
		}
		return commandOutput(id, text, false)
	}
	return nil
}

func commandHistory(messages []any) string {
	if len(messages) == 0 {
		return "No conversation history yet."
	}
	lines := []string{"Conversation History", "────────────────────────────────────────"}
	for i, raw := range messages {
		m, _ := raw.(map[string]any)
		role := strOrEmpty(m["role"])
		label := map[string]string{"user": "You", "assistant": "Hermes", "tool": "Tool", "system": "System"}[role]
		if label == "" {
			label = "Unknown"
		}
		text := strOrEmpty(m["text"])
		if text == "" {
			text = strOrEmpty(m["context"])
		}
		text = strings.TrimSpace(text)
		if r := []rune(text); len(r) > 400 {
			text = string(r[:400]) + "..."
		}
		if text == "" {
			text = "(no text)"
		}
		lines = append(lines, fmt.Sprintf("[%s #%d] %s", label, i+1, text))
	}
	return strings.Join(lines, "\n")
}

func dispatchCommand(viaSlash bool) Handler {
	return func(c Conn, id any, p map[string]any) any {
		sid := strOrEmpty(p["session_id"])
		var s liveSession
		liveMu.Lock()
		ptr := liveByRuntime[sid]
		if ptr != nil {
			s = *ptr
			s.options = maps.Clone(ptr.options)
			s.History = slices.Clone(ptr.History)
		}
		liveMu.Unlock()
		if ptr == nil && viaSlash || s.authoritative && c.Authority == nil {
			return Err(id, 4001, "session not found")
		}
		name, arg := strings.TrimLeft(strOrEmpty(p["name"]), "/"), strOrEmpty(p["arg"])
		if viaSlash {
			cmd := strings.TrimSpace(strOrEmpty(p["command"]))
			if cmd == "" {
				return Err(id, 4004, "empty command")
			}
			cmd = strings.TrimLeft(cmd, "/")
			if fields := strings.Fields(cmd); len(fields) > 0 {
				name = strings.ToLower(fields[0])
				arg = strings.TrimSpace(strings.TrimPrefix(cmd, fields[0]))
			}
		} else if def := slash.Resolve(name); def != nil {
			name = def.Name
		}
		if repl, ok := slash.RetiredReplacement[slash.NormalizeName(name)]; ok {
			return commandOutput(id, "`/"+slash.NormalizeName(name)+"` is now `/"+repl+"`.", viaSlash)
		}
		if s.ProfileHome == "" {
			s.ProfileHome = hermesHomeDir()
		}
		if profile := strings.TrimSpace(strOrEmpty(p["profile"])); ptr == nil && profile != "" {
			dir, ok := projectHome(profile)
			if !ok {
				return Err(id, 4064, fmt.Sprintf("Profile '%s' does not exist.", profile))
			}
			s.ProfileHome = dir
		}
		if cwd := s.ToolState.WorkingDirectory(); cwd != "" {
			if st, err := os.Stat(cwd); err == nil && st.IsDir() {
				s.CWD = cwd
			}
		}
		if s.CWD == "" {
			s.CWD, _ = os.Getwd()
		}
		if viaSlash {
			switch name {
			case "browser":
				return browserSlash(c, id, s, arg, true)
			case "clear":
				return commandOutput(id, "Screen clear is terminal-only; desktop/TUI chat left unchanged.", true)
			case "models":
				return commandOutput(id, "Use /model to view or switch the current model; desktop users can also open the model picker.", true)
			case "rename":
				return commandOutput(id, "Use /title <name> to rename this session.", true)
			case "effort":
				return commandOutput(id, "Use /reasoning <effort> to change reasoning effort.", true)
			case "status":
				return liveMethod(c, "session.status", id, p)
			case "history":
				return commandOutput(id, commandHistory(s.History), true)
			case "model":
				if arg == "" {
					model := s.Model
					if model == "" {
						model = "(unknown)"
					} else if provider := strOrEmpty(s.options["provider"]); provider != "" {
						model += " (" + provider + ")"
					}
					return commandOutput(id, "Current model: "+model, true)
				}
			case "backup":
				f := strings.Fields(strings.ToLower(arg))
				if len(f) > 1 && f[0] == "snapshot" && (f[1] == "restore" || f[1] == "rewind") {
					return Err(id, 4018, "snapshot restore mutates live config/state; use command.dispatch for /backup snapshot restore")
				}
			}
		}
		pending := slices.Contains([]string{"retry", "queue", "q", "steer", "plan", "goal", "loop", "moa", "undo", "learn", "init", "compress", "compact"}, name)
		if !viaSlash || pending {
			if r := quickCommand(c, id, s, name); r != nil {
				return r
			}
		}
		if !viaSlash || slash.Resolve(name) == nil {
			if r := dispatchSkills(id, s, name, arg, viaSlash); r != nil {
				return r
			}
		}
		switch name {
		case "queue", "q", "steer":
			if name == "q" {
				name = "queue"
			}
			if arg == "" {
				return Err(id, 4004, "usage: /"+name+" <prompt>")
			}
			result := map[string]any{"type": "send", "message": arg}
			if name == "steer" && !s.Running {
				shown := arg
				if r := []rune(arg); len(r) > 80 {
					shown = string(r[:80]) + "..."
				}
				result["notice"] = "No agent running; sent as next turn: " + shown
			}
			return OK(id, result)
		case "plan", "learn", "init":
			return OK(id, map[string]any{"type": "send", "message": slash.CommandPrompt(name, arg, s.CWD)})
		case "undo", "retry":
			return rewindCommand(id, ptr, name, arg)
		case "goal", "loop":
			if ptr == nil {
				return Err(id, 4001, "no active session")
			}
			if s.SessionKey == "" {
				return Err(id, 4001, "no session key")
			}
		}
		if !viaSlash && !pending && !slices.Contains([]string{"memory", "skills", "backup"}, name) {
			return Err(id, 4018, "not a quick/plugin/bundle/skill command: "+name)
		}
		env := liveSlashEnv(s)
		env.LocalDiff = c.LocalOperator && c.OwnerCapabilities == nil && c.Authority == nil
		env.HermesHome = s.ProfileHome
		env.HasAgent = len(s.History) > 0
		if ptr != nil {
			env.CheckpointManager = checkpoints.New(s.ProfileHome, s.CWD, truthy(s.options["checkpoints"]))
		}
		if filepath.Base(filepath.Dir(s.ProfileHome)) == "profiles" {
			env.Profile = filepath.Base(s.ProfileHome)
		}
		for _, row := range s.History {
			m, _ := row.(map[string]any)
			env.History = append(env.History, slash.HistoryMessage{Role: strOrEmpty(m["role"]), Content: strOrEmpty(m["text"])})
		}
		res := slash.Dispatch(strings.TrimSpace("/"+name+" "+arg), env)
		if res.Prompt != "" {
			return OK(id, map[string]any{"type": "send", "message": res.Prompt})
		}
		return commandOutput(id, strings.TrimSpace(res.Output), viaSlash && !pending)
	}
}
