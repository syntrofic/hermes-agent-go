package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/agent"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/slash"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func resumeRequested(c *Ctx) bool {
	return strArg(c, "resume") != "" || strArg(c, "continue_last") != "" || boolArg(c, "continue_last")
}

// Resolve the workspace before going back to the selected session's cwd.
func resumeWorkspace() string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "git", "rev-parse", "--show-toplevel").Output(); err == nil {
		if root := strings.TrimSpace(string(out)); root != "" {
			return root
		}
	}
	cwd, _ := os.Getwd()
	return cwd
}

var invalidTerminalID = regexp.MustCompile(`[^A-Za-z0-9._-]`)

func terminalSessionPath(c *Ctx) string {
	if cfg, err := config.Load(home.ConfigPath()); err == nil {
		if v, ok := config.GetNested(cfg, []string{"session", "terminal_continue"}); ok && v == false {
			return ""
		}
	}
	path := func(key, value string) string {
		id := invalidTerminalID.ReplaceAllString(strings.Trim(strings.TrimSpace(value), "/"), "-")
		return filepath.Join(home.Dir(), "terminal-sessions", key+"-"+id[:min(len(id), 120)])
	}
	for _, stream := range []any{c.Stdin, c.Stdout} {
		f, ok := stream.(*os.File)
		if !ok || !stdinIsTTY(f) {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		cmd := exec.CommandContext(ctx, "tty")
		cmd.Stdin = f
		out, err := cmd.Output()
		cancel()
		if err == nil && len(out) > 0 {
			return path("tty", string(out))
		}
	}
	for _, key := range []string{"ZELLIJ_PANE_ID", "TMUX_PANE", "KITTY_WINDOW_ID", "WEZTERM_PANE", "TERM_SESSION_ID", "WT_SESSION"} {
		if value := os.Getenv(key); value != "" {
			return path(strings.ToLower(key), value)
		}
	}
	return ""
}

func readTerminalSession(path string) string {
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var crumb struct {
		ID   string   `json:"session_id"`
		Time *float64 `json:"ts"`
	}
	if json.Unmarshal(data, &crumb) != nil || crumb.Time != nil && float64(time.Now().Unix())-*crumb.Time > 30*86400 {
		return ""
	}
	return strings.TrimSpace(crumb.ID)
}

func saveTerminalSession(path, id string) {
	if path == "" || id == "" {
		return
	}
	cwd, _ := os.Getwd()
	dir := filepath.Dir(path)
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	f, err := os.CreateTemp(dir, ".session-*")
	if err != nil {
		return
	}
	err = json.NewEncoder(f).Encode(map[string]any{"session_id": id, "cwd": cwd, "ts": float64(time.Now().UnixNano()) / 1e9})
	if f.Close() != nil || err != nil || os.Rename(f.Name(), path) != nil {
		_ = os.Remove(f.Name())
	}
}

func selectResumeSession(c *Ctx, crumb string) (store.Session, bool) {
	ref := strArg(c, "resume")
	continuing := ref == ""
	if continuing {
		ref = strArg(c, "continue_last")
	}
	bare := continuing && ref == ""
	latest := bare || !continuing && strings.EqualFold(strings.TrimSpace(ref), "latest")
	tui := boolArg(c, "tui") || boolArg(c, "tui_native")
	kind := "CLI"
	if tui {
		kind = "TUI"
	}
	if bare && boolArg(c, "create_if_missing") {
		fmt.Fprintln(c.Stderr, "--create-if-missing requires a session name: `-c <name> --create-if-missing`")
	}
	path := store.DefaultPath(home.Dir())
	var session store.Session
	var found bool
	if store.Exists(path) {
		db, err := store.OpenReadOnly(path)
		if err != nil {
			fmt.Fprintf(c.Stderr, openStoreFailed, err)
			return session, false
		}
		defer db.Close()
		if bare {
			if id := readTerminalSession(crumb); id != "" {
				if _, ok, _ := db.LookupSession(id); ok {
					ref, latest = id, false
				}
			}
		}
		workspace := ""
		if latest {
			workspace = resumeWorkspace()
		}
		session, found, err = db.ResolveResume(ref, workspace, latest, tui)
		if err != nil {
			fmt.Fprintln(c.Stderr, "hermes:", err)
			return session, false
		}
		if found {
			return session, true
		}
	}
	switch {
	case bare:
		fmt.Fprintf(c.Stderr, "No previous %s session to continue. Start a new one with `hermes`, or list sessions with `hermes sessions list`.\n", kind)
	case latest:
		fmt.Fprintf(c.Stdout, "No previous %s session found to resume.\nUse 'hermes sessions list' to see available sessions.\n", kind)
	case continuing && boolArg(c, "create_if_missing"):
		if title, err := store.SanitizeTitle(ref); err == nil && title != "" {
			if db, err := store.Open(path); err == nil {
				defer db.Close()
				session, err = db.CreateSession(store.Session{ID: agent.NewSessionID(time.Now()), Title: title, Source: "cli", CreatedSource: "cli"})
				if err == nil {
					cwd, _ := os.Getwd()
					_, _, _ = db.UpdateSessionCWD(session.ID, cwd, "", "", false)
					return session, true
				}
			}
		}
		fmt.Fprintf(c.Stderr, "No session found matching '%s' and a new titled session could not be created.\n", ref)
	case continuing:
		fmt.Fprintf(c.Stderr, "No session found matching '%s'.\nUse 'hermes sessions list' to see available sessions, or pass --create-if-missing to start a new session with that title.\n", ref)
	default:
		fmt.Fprintf(c.Stderr, "Session not found: %s\n", ref)
	}
	return session, false
}

func runResumedChat(c *Ctx, query string, finite bool) int {
	cwd, _ := os.Getwd()
	if cwd != "" {
		defer os.Chdir(cwd)
	}
	inDir := strArg(c, "in_dir")
	if inDir != "" {
		dir, err := filepath.Abs(expandUser(inDir))
		if stat, e := os.Stat(dir); err != nil || e != nil || !stat.IsDir() {
			fmt.Fprintf(c.Stdout, "Error: --in directory not found: %s\n", inDir)
			return 1
		}
		if err = os.Chdir(dir); err != nil {
			fmt.Fprintf(c.Stdout, "Error: cannot enter --in directory %s: %v\n", inDir, err)
			return 1
		}
		if old := os.Getenv("TERMINAL_CWD"); strings.TrimSpace(old) != "" {
			defer os.Setenv("TERMINAL_CWD", old)
			os.Setenv("TERMINAL_CWD", dir)
		}
	}
	if !resolveForeignResume(c) {
		return 1
	}
	crumb := terminalSessionPath(c)
	session, ok := selectResumeSession(c, crumb)
	if !ok {
		return 1
	}
	if dir := strings.TrimSpace(session.CWD); dir != "" && inDir == "" && !boolArg(c, "no_restore_cwd") && !boolArg(c, "worktree") {
		target, err := os.Stat(dir)
		local, _ := os.Stat(".")
		if err != nil || !target.IsDir() {
			fmt.Fprintf(c.Stdout, "⚠ session's recorded dir is gone (%s); staying in %s\n", browseClean(dir), cwd)
		} else if !os.SameFile(local, target) {
			if err = os.Chdir(dir); err != nil {
				fmt.Fprintln(c.Stderr, "hermes:", err)
				return 1
			}
			fmt.Fprintf(c.Stdout, "↪ restored workspace dir: %s\n", browseClean(dir))
		}
	}
	if query != "" && finite && !slash.LooksLikeSlashCommand(strings.TrimSpace(query)) {
		return runSessionTurn(c, query, session.ID)
	}
	return runChatLoop(c, query, &session, finite)
}
