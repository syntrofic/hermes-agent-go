package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/agent"
	"github.com/syntrofic/hermes-agent-go/internal/checkpoints"
	"github.com/syntrofic/hermes-agent-go/internal/estop"
	"github.com/syntrofic/hermes-agent-go/internal/gitprobe"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/slash"
	"github.com/syntrofic/hermes-agent-go/internal/store"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

// A chat owns a tool state and one conversation ID until /new or /resume.
// Delay the first insert so help, completion, and quit work without a model.
type chatLoop struct {
	edit      *promptSelection
	c         *Ctx
	env       *slash.Env
	state     *tools.SessionState
	editor    *chatEditor
	persisted bool
	crumb     string
	modelNext *turnRuntime
}

type turnRuntime struct {
	model, provider, baseURL, reasoning string
}

func runScriptableChat(c *Ctx) int { return runChatLoop(c, "", nil, false) }

func runChatLoop(c *Ctx, initial string, resume *store.Session, finite bool) int {
	l := chatLoop{c: c, env: buildSlashEnv(c), state: tools.NewFiniteSessionState()}
	defer func() { l.state.ReleaseProcesses() }()
	defer func() { tools.ReleaseComputerUse(home.Dir(), l.env.SessionID) }()
	env := l.env
	env.CheckpointManager = checkpoints.New(home.Dir(), env.WorkingDir, nsBool(l.c.Args, "checkpoints"))
	env.MintSessionID = func() string { return agent.NewSessionID(time.Now()) }
	env.SessionID = env.MintSessionID()
	env.ResetSession = func() error {
		_, err := l.command("/new")
		return err
	}
	env.SetWorkingDirectory = func(dir string) { l.state.TermCWD = dir }
	env.SetModelRuntime = func(route slash.ModelRuntime, once bool) {
		if once {
			l.modelNext = &turnRuntime{model: route.Model, provider: route.Provider, baseURL: route.BaseURL, reasoning: route.Reasoning}
		}
	}
	bindSlashAttachments(c, env)
	if !finite {
		l.crumb = terminalSessionPath(c)
	}
	if resume != nil {
		env.SessionID, env.Title = resume.ID, resume.Title
		l.persisted = true
		l.refresh()
		if !finite {
			saveTerminalSession(l.crumb, env.SessionID)
		}
	}
	scanner := bufio.NewScanner(c.Stdin)
	scanner.Buffer(make([]byte, 65536), 1<<20)
	if !finite && stdinIsTTY(c.Stdin) && stdoutIsTTY(c.Stdout) {
		l.editor = newChatEditor(c)
		env.ConfirmDestructive = l.editor.confirm
		env.Redraw = func() { fmt.Fprint(c.Stdout, "\x1b[2J\x1b[H") }
		if resume != nil {
			fmt.Fprintf(c.Stdout, "Resumed session: %s (%d messages)\n", browseClean(env.SessionID), env.MessageCount)
		} else if !nsBool(c.Args, "quiet") {
			fmt.Fprintln(c.Stdout, env.VersionText)
			fmt.Fprintln(c.Stdout, "/help for commands · /quit to exit")
		}
	}
	for line := initial; ; line = "" {
		if line == "" {
			if finite {
				return 0
			}
			if l.editor != nil {
				v, err := l.editor.read("❯ ")
				if err == io.EOF {
					fmt.Fprintln(c.Stdout)
					return 0
				}
				if err != nil {
					return l.fail(err)
				}
				line = v
			} else {
				if !scanner.Scan() {
					if err := scanner.Err(); err != nil {
						return l.fail(err)
					}
					return 0
				}
				line = strings.TrimSuffix(scanner.Text(), "\r")
			}
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		if slash.LooksLikeSlashCommand(strings.TrimSpace(line)) {
			if l.edit != nil {
				l.edit = nil
				fmt.Fprintln(c.Stdout, "  ↺ Rewind cancelled; nothing was removed.")
				if strings.EqualFold(strings.TrimSpace(line), "/cancel") {
					continue
				}
			}
			exit, err := l.command(line)
			if err != nil {
				if code := l.fail(err); l.editor == nil {
					return code
				}
			}
			if exit {
				return 0
			}
		} else if code := l.turn(line); code != 0 && l.editor == nil {
			return code
		}
		if finite {
			return 0
		}
	}
}

func (l *chatLoop) fail(err error) int { fmt.Fprintln(l.c.Stderr, "hermes:", err); return 1 }

func (l *chatLoop) refresh() {
	env := l.env
	env.Recent = nil
	env.Histories = map[string][]slash.HistoryMessage{}
	fillSlashSessions(env)
	history, ok := env.Histories[env.SessionID]
	if !ok {
		rows, err := loadSessionMessages(env.SessionID)
		if err != nil {
			return
		}
		history = historyFromStore(rows)
		env.Histories[env.SessionID] = history
	}
	env.History = history
	env.MessageCount = len(history)
	env.HasAgent = len(history) > 0
}

func (l *chatLoop) command(line string) (bool, error) {
	env := l.env
	before, title := env.SessionID, env.Title
	env.SessionCWD = l.state.WorkingDirectory
	res := slash.Dispatch(line, env)
	if res.HistoryAction != "" {
		return false, l.historyAction(res.HistoryAction, res.Argument)
	}
	if res.Prompt != "" {
		if code := l.turn(res.Prompt); code != 0 {
			return false, fmt.Errorf("command turn failed (exit %d)", code)
		}
		return false, nil
	}
	if env.SessionID != before {
		tools.ReleaseComputerUse(home.Dir(), before)
		l.state.ReleaseProcesses()
		l.state = tools.NewFiniteSessionState()
		_, l.persisted = env.Histories[env.SessionID]
		if l.persisted {
			saveTerminalSession(l.crumb, env.SessionID)
			l.refresh()
		}
	} else if l.persisted && (res.DeleteSession || env.Title != title) {
		db, err := store.Open(store.DefaultPath(home.Dir()))
		if err != nil {
			env.Title = title
			return false, err
		}
		defer db.Close()
		if res.DeleteSession {
			if _, err = db.DeleteSession(env.SessionID); err != nil {
				return false, err
			}
			if l.crumb != "" && readTerminalSession(l.crumb) == env.SessionID {
				_ = os.Remove(l.crumb)
			}
			l.persisted = false
		} else if _, err = db.SetUserTitle(env.SessionID, env.Title); err != nil {
			env.Title = title
			return false, err
		}
	}
	fmt.Fprint(l.c.Stdout, res.Output)
	return res.Exit, nil
}

func (l *chatLoop) create() error {
	db, err := store.Open(store.DefaultPath(home.Dir()))
	if err != nil {
		return err
	}
	defer db.Close()
	env := l.env
	_, err = db.CreateSession(store.Session{ID: env.SessionID, Title: env.Title, Source: "local", CreatedSource: "cli", Model: env.Model})
	if err != nil {
		return err
	}
	l.persisted = true
	saveTerminalSession(l.crumb, env.SessionID)
	if cwd, err := os.Getwd(); err == nil {
		branch, root := gitprobe.LocalMeta(cwd)
		if _, _, err = db.UpdateSessionCWD(env.SessionID, cwd, branch, root, true); err != nil {
			return err
		}
	}
	return nil
}

func (l *chatLoop) turn(line string) int {
	if notice := estop.Reply(home.Dir()); notice != "" {
		fmt.Fprintln(l.c.Stdout, notice)
		return 0
	}
	if !l.persisted {
		if err := l.create(); err != nil {
			return l.fail(err)
		}
	}
	opts := turnOptions(l.c, line, l.env.SessionID)
	if l.modelNext != nil {
		opts.Model, opts.Provider, opts.BaseURL, opts.Reasoning = l.modelNext.model, l.modelNext.provider, l.modelNext.baseURL, l.modelNext.reasoning
		l.modelNext = nil
	}
	if l.env.ConsumeImages != nil {
		for _, image := range l.env.ConsumeImages() {
			opts.Images = append(opts.Images, chatcompletions.Image{Base64: image.Base64, MIME: image.MIME})
		}
	}
	opts.ChatState = l.state
	opts.Yolo = l.env.YOLO
	if l.edit != nil {
		db, turn, err := l.beginEdit()
		if err != nil {
			return l.fail(err)
		}
		defer db.Close()
		defer turn.Release()
		opts.Turn = turn
	}
	ctx := context.Background()
	if l.editor != nil {
		var stop context.CancelFunc
		ctx, stop = signal.NotifyContext(ctx, os.Interrupt)
		defer stop()
		opts.Clarify = l.editor.clarify
		prompts := &vaultPrompts{c: l.c, edit: l.editor}
		opts.VaultPrompt = prompts.prompt
		opts.VaultApproval = prompts.approve
		opts.ComputerApproval = prompts.approveComputerUse
		opts.Approval = prompts.approveCommand
	}
	code := agent.RunOneshot(ctx, l.c.Stdout, l.c.Stderr, opts)
	if code == 0 {
		l.refresh()
	}
	return code
}
