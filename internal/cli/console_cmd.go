package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	commandconsole "github.com/syntrofic/hermes-agent-go/internal/console"
	"github.com/syntrofic/hermes-agent-go/internal/cron"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func init() { Register("console", cmdConsole) }
func cmdConsole(c *Ctx) int {
	tty := stdinIsTTY(c.Stdin)
	engine := commandconsole.Engine{Home: home.Dir(), Run: runConsoleCommand}
	reader := bufio.NewReader(c.Stdin)
	if tty {
		fmt.Fprintln(c.Stdout, "Hermes Console. Type \x60help\x60 for commands, \x60exit\x60 to quit.")
	}
	for {
		if tty {
			fmt.Fprint(c.Stdout, "hermes> ")
		}
		line, err := reader.ReadString('\n')
		if err != nil && line == "" {
			if tty {
				fmt.Fprintln(c.Stdout)
			}
			return 0
		}
		result := engine.Execute(context.Background(), line, false)
		if result.Status == "confirm_required" {
			if !tty {
				fmt.Fprintln(c.Stderr, "Confirmation required: "+result.Confirmation)
				return 1
			}
			fmt.Fprint(c.Stdout, result.Confirmation+" [y/N] ")
			response, _ := reader.ReadString('\n')
			answer := strings.ToLower(strings.TrimSpace(response))
			if answer != "y" && answer != "yes" {
				fmt.Fprintln(c.Stdout, "Cancelled.")
				continue
			}
			result = engine.Execute(context.Background(), result.Command, true)
		}
		if result.Output != "" {
			w := c.Stdout
			if result.Status == "error" {
				w = c.Stderr
			}
			fmt.Fprintln(w, result.Output)
		}
		if result.Status == "exit" {
			return 0
		}
	}
}

func runConsoleCommand(ctx context.Context, dir string, req commandconsole.Request) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if dir != home.Dir() {
		return "", errors.New("Console profile mismatch.")
	}
	spec, ok := commandconsole.Allowed(req.Path)
	if !ok {
		return "", errors.New("Unsupported Hermes Console command.")
	}
	args := req.Args
	usage := fmt.Errorf("Usage: %s", spec.Usage)
	switch req.Path {
	case "config path", "version", "status", "doctor", "config show", "cron status", "config migrate", "sessions stats", "profile":
		if len(args) > 0 {
			return "", usage
		}
	case "config set", "sessions rename":
		if len(args) < 2 {
			return "", usage
		}
		args = []string{args[0], strings.Join(args[1:], " ")}
	case "cron pause", "cron run":
		if len(args) != 1 {
			return "", usage
		}
	case "cron list":
		if len(args) > 0 && (len(args) != 1 || args[0] != "--all") {
			return "", usage
		}
	case "logs":
		if slices.Contains(args, "-f") || slices.Contains(args, "--follow") {
			return "", errors.New("\x60logs -f\x60 is not available in Hermes Console.")
		}
	}
	if req.Path == "version" {
		var out bytes.Buffer
		runVersion(&Ctx{Stdout: &out, Stderr: &out})
		return out.String(), nil
	}
	if req.Path == "config path" {
		return home.ConfigPath(), nil
	}
	root, err := Root()
	if err != nil {
		return "", err
	}
	argv := append(strings.Fields(req.Path), args...)
	ns, pe := root.Parse(argv)
	if pe != nil {
		if pe.Code == 0 {
			return pe.Stdout, nil
		}
		return "", errors.New(strings.TrimSpace(pe.Stdout + pe.Stderr))
	}
	// Never allow an extra argument to expand a read-only prefix to a mutator.
	if commandPath(root, argv, ns) != req.Path {
		return "", usage
	}
	var stdout, stderr bytes.Buffer
	c := &Ctx{Argv: argv, Args: ns, Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr}
	if _, ok := ns["yes"]; ok {
		ns["yes"] = true
	}
	switch req.Path {
	case "status":
		ns["full"] = true
		ns["deep"] = false
	case "logs":
		if boolArg(c, "follow") {
			return "", errors.New("\x60logs -f\x60 is not available in Hermes Console.")
		}
		if n := intArg(c, "lines", 50); n < 1 || n > 500 {
			return "", errors.New("logs --lines must be between 1 and 500")
		}
	case "import", "checkpoints prune", "checkpoints clear", "checkpoints clear-legacy":
		ns["force"] = true
	case "plugins install":
		if !boolArg(c, "enable") {
			ns["no_enable"] = true
		}
	case "auth add":
		if v := strArg(c, "auth_type"); (v == "api-key" || v == "api_key") && strArg(c, "api_key") == "" {
			return "", errors.New("auth add --type api-key requires --api-key in Hermes Console.")
		}
	case "sessions list", "sessions stats":
		return consoleSessions(dir, req.Path, intArg(c, "limit", 20))
	case "cron pause", "cron resume", "cron run":
		action := strings.TrimPrefix(req.Path, "cron ")
		ref := strArg(c, "job_id")
		if ref == "" && len(args) > 0 {
			ref = args[0]
		}
		job, err := cronStore().ConsoleChange(action, ref, strArg(c, "run_at"), boolArg(c, "run_now"))
		if err != nil {
			return "", err
		}
		verb := map[string]string{"pause": "Paused", "resume": "Resumed", "run": "Triggered"}[action]
		name := job.Name
		if name == "" {
			name = "(unnamed)"
		}
		return fmt.Sprintf("%s job: %s (%s) [%s]", verb, name, job.ID, cron.EffectiveState(job)), nil
	}
	handler := handlers[req.Path]
	if handler == nil {
		return "", fmt.Errorf("Command unavailable: %s", req.Path)
	}
	code := handler(c)
	text := strings.TrimRight(stdout.String()+stderr.String(), " \t\r\n")
	if code != 0 {
		if text == "" {
			text = fmt.Sprintf("Command exited with status %d", code)
		}
		return "", errors.New(strings.TrimSpace(text))
	}
	if req.Path == "status" {
		lines := strings.Split(text, "\n")
		n := len(lines)
		if n >= 2 && strings.HasPrefix(strings.TrimSpace(lines[n-2]), "Run 'hermes doctor'") && strings.HasPrefix(strings.TrimSpace(lines[n-1]), "Run 'hermes setup'") {
			text = strings.TrimRight(strings.Join(lines[:n-2], "\n"), "\n \t─━=-")
		}
	}
	return text, nil
}

func consoleSessions(dir, path string, limit int) (string, error) {
	if limit < 1 || limit > 200 {
		return "", errors.New("sessions list --limit must be between 1 and 200")
	}
	dbpath := store.DefaultPath(dir)
	if !store.Exists(dbpath) {
		if path == "sessions list" {
			return "No sessions found.", nil
		}
		return "Total sessions: 0\nListable sessions: 0\nTotal messages: 0", nil
	}
	db, err := store.OpenReadOnly(dbpath)
	if err != nil {
		return "", err
	}
	defer db.Close()
	var b strings.Builder
	if path == "sessions stats" {
		total, err := db.CountSessions()
		if err != nil {
			return "", err
		}
		msgs, err := db.CountMessages()
		if err != nil {
			return "", err
		}
		var listable int
		if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM sessions WHERE archived=0 AND parent_session_id IS NULL AND source NOT IN ('kanban','tool','oneshot')`).Scan(&listable); err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "Total sessions: %d\nListable sessions: %d\nTotal messages: %d", total, listable, msgs)
		for _, src := range []string{"cli", "tui", "telegram", "discord", "slack", "cron"} {
			count, err := db.SurfaceSessionCount(src)
			if err != nil {
				return "", err
			}
			if count > 0 {
				fmt.Fprintf(&b, "\n  %s: %d", src, count)
			}
		}
		return b.String(), nil
	}
	entries, _, err := db.ListRich(store.ListOpts{Console: true, Limit: limit, Now: time.Now()})
	if err != nil {
		return "", err
	}
	if len(entries) == 0 {
		return "No sessions found.", nil
	}
	fmt.Fprintf(&b, "%-32s %-12s %5s  Title / Preview\n%s", "ID", "Source", "Msgs", strings.Repeat("-", 82))
	for _, row := range entries {
		title := row.Title
		if title == "" {
			title = row.Preview
		}
		src := row.Source
		if src == "" {
			src = "-"
		}
		fmt.Fprintf(&b, "\n%-32.32s %-12.12s %5d  %.60s", row.ID, src, row.MessageCount, strings.ReplaceAll(title, "\n", " "))
	}
	return b.String(), nil
}

// Web requests use a one-shot process so a profile-scoped config write or a
// cancelled long command cannot alter the server's own environment.
func consoleProcess(ctx context.Context, dir string, req commandconsole.Request) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if strings.HasSuffix(exe, ".test") {
		return runConsoleCommand(ctx, dir, req)
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, exe, "__console_request__")
	cmd.Stdin = bytes.NewReader(payload)
	cmd.Env = append(os.Environ(), "HERMES_HOME="+dir, "NO_COLOR=1", "TERM=dumb")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return "", errors.New(strings.TrimSpace(string(exit.Stderr)))
		}
		return "", err
	}
	return string(out), nil
}
func consoleWorker() int {
	var req commandconsole.Request
	if err := json.NewDecoder(io.LimitReader(os.Stdin, 2<<20)).Decode(&req); err != nil {
		return 2
	}
	out, err := runConsoleCommand(context.Background(), home.Dir(), req)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Fprint(os.Stdout, out)
	return 0
}
