package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

func useTUI(c *Ctx) bool {
	if boolArg(c, "cli") {
		return false
	}
	if boolArg(c, "tui") || boolArg(c, "tui_native") {
		return true
	}
	if !stdinIsTTY(c.Stdin) || !stdoutIsTTY(c.Stdout) {
		return false
	}
	if os.Getenv("HERMES_TUI") == "1" {
		return true
	}
	if cfg, err := config.Load(home.ConfigPath()); err == nil {
		v, _ := config.GetNested(cfg, []string{"display", "interface"})
		return strings.EqualFold(strings.TrimSpace(fmt.Sprint(v)), "tui")
	}
	return false
}

func tuiEnv(c *Ctx, dir, exe, cwd, active, resume, query string) []string {
	native := boolArg(c, "tui_native")
	var extra []string
	if cfg, err := config.Load(home.ConfigPath()); err == nil {
		if val, ok := config.GetNested(cfg, []string{"display", "tui_native"}); ok && !native {
			switch strings.ToLower(strings.TrimSpace(fmt.Sprint(val))) {
			case "true", "yes", "on", "1":
				native = true
			}
		}
		if val, ok := config.GetNested(cfg, []string{"terminal", "client_env_passthrough"}); ok {
			if items, ok := val.([]any); ok {
				for _, it := range items {
					if name, ok := it.(string); ok {
						extra = append(extra, strings.TrimSpace(name))
					}
				}
			}
		}
	}
	environ := os.Environ()
	client, _ := json.Marshal(tools.ClientEnvironment(environ, extra, true))
	env := map[string]string{}
	for _, entry := range environ {
		k, v, _ := strings.Cut(entry, "=")
		switch k {
		case "HERMES_TUI_RESUME", "HERMES_TUI_OWNER_PID", "HERMES_TUI_RESUME_ARGV", "HERMES_TUI_RESUME_SESSION_ONLY", "HERMES_TUI_CWD", "OSC7577_TOKEN":
			continue
		}
		env[k] = v
	}
	if env["NODE_ENV"] == "" {
		env["NODE_ENV"] = "production"
	}
	if !strings.Contains(env["NODE_OPTIONS"], "--max-old-space-size=") {
		env["NODE_OPTIONS"] = strings.TrimSpace(env["NODE_OPTIONS"] + " --max-old-space-size=8192")
	}
	env["HERMES_TUI_DIR"] = dir
	env["HERMES_PYTHON"] = exe
	env["HERMES_PYTHON_SRC_ROOT"] = filepath.Dir(dir)
	env["HERMES_HOME"], _ = filepath.Abs(home.Dir())
	env["HERMES_CWD"] = cwd
	if env["TERMINAL_ENV"] == "" || env["TERMINAL_ENV"] == "local" {
		env["TERMINAL_CWD"] = cwd
		env["HERMES_TUI_CWD"] = cwd
	}
	env["HERMES_TUI_ACTIVE_SESSION_FILE"] = active
	env["HERMES_TUI_CLIENT_ENV"] = string(client)
	env["HERMES_TUI_NATIVE"] = "0"
	if native {
		env["HERMES_TUI_NATIVE"] = "1"
	}
	for k, key := range map[string]string{
		"HERMES_MODEL": "model", "HERMES_INFERENCE_MODEL": "model", "HERMES_TUI_PROVIDER": "provider", "HERMES_INFERENCE_PROVIDER": "provider",
		"HERMES_TUI_TOOLSETS": "toolsets", "HERMES_TUI_SKILLS": "skills", "HERMES_TUI_IMAGE": "image",
	} {
		v := strArg(c, key)
		if items := listArg(c, key); len(items) > 0 {
			v = strings.Join(items, ",")
		}
		if v != "" {
			env[k] = v
		}
	}
	for k, flag := range map[string]string{"HERMES_TUI_CHECKPOINTS": "checkpoints", "HERMES_TUI_PASS_SESSION_ID": "pass_session_id", "HERMES_ACCEPT_HOOKS": "accept_hooks", "HERMES_YOLO": "yolo"} {
		if boolArg(c, flag) {
			env[k] = "1"
		}
	}
	if query != "" {
		env["HERMES_TUI_QUERY"] = query
	}
	if resume != "" {
		env["HERMES_TUI_RESUME"] = resume
	}
	if n := intArg(c, "max_turns", 0); n > 0 {
		env["HERMES_TUI_MAX_TURNS"] = strconv.Itoa(n)
	}
	if boolArg(c, "verbose") {
		env["HERMES_TUI_TOOL_PROGRESS"] = "verbose"
	} else if boolArg(c, "quiet") {
		env["HERMES_TUI_TOOL_PROGRESS"] = "off"
	}
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	return out
}

func launchTUI(c *Ctx, query string) int {
	if !stdinIsTTY(c.Stdin) {
		fmt.Fprintln(c.Stdout, "hermes-tui: no TTY")
		return 0
	}
	fail := func(e any) int { fmt.Fprintln(c.Stderr, "hermes-tui:", e); return 1 }
	exe, err := os.Executable()
	if err != nil {
		return fail(err)
	}
	dir := os.Getenv("HERMES_TUI_DIR")
	if dir == "" {
		dir = filepath.Join(filepath.Dir(exe), "ui-tui")
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return fail(err)
	}
	entry := filepath.Join(dir, "dist", "entry.js")
	argv := []string{"--expose-gc", entry}
	if boolArg(c, "tui_dev") {
		entry = filepath.Join(dir, "src", "entry.tsx")
		argv = []string{"--expose-gc", "--import", "tsx", entry}
	}
	if st, e := os.Stat(entry); e != nil || !st.Mode().IsRegular() {
		return fail("missing " + entry + " (run scripts/build_frontends.sh or set HERMES_TUI_DIR)")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fail(err)
	}
	resume := ""
	crumb := terminalSessionPath(c)
	if resumeRequested(c) {
		c.Args["tui"] = true
		selected, ok := selectResumeSession(c, crumb)
		if !ok {
			return 1
		}
		resume = selected.ID
		if !boolArg(c, "no_restore_cwd") && selected.CWD != "" {
			if st, e := os.Stat(selected.CWD); e == nil && st.IsDir() {
				cwd = selected.CWD
			}
		}
	}
	if in := strArg(c, "in_dir"); in != "" {
		abs, e := filepath.Abs(expandUser(in))
		if st, se := os.Stat(abs); e != nil || se != nil || !st.IsDir() {
			return fail("directory not found: " + in)
		}
		cwd = abs
	}
	active, err := os.CreateTemp("", "hermes-tui-active-session-*.json")
	if err != nil {
		return fail(err)
	}
	active.Close()
	defer os.Remove(active.Name())
	cmd := exec.Command("node", argv...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.Stdin, c.Stdout, c.Stderr
	cmd.Env = tuiEnv(c, dir, exe, cwd, active.Name(), resume, query)
	err = cmd.Run()
	if id := readTerminalSession(active.Name()); id != "" {
		saveTerminalSession(crumb, id)
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode()
	}
	if err != nil {
		return fail(err)
	}
	return 0
}
