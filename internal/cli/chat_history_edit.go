package cli

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/store"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

type promptSelection struct {
	session string
	number  int
	point   store.EditPoint
}

// The editor reads this buffer before stdin. Control characters from a saved
// transcript must never become key presses or trigger an immediate submit.
type editReader struct {
	input   *os.File
	pending *strings.Reader
}

func (r *editReader) Read(p []byte) (int, error) {
	if r.pending != nil && r.pending.Len() != 0 {
		return r.pending.Read(p)
	}
	return r.input.Read(p)
}
func (r *editReader) prefill(text string) {
	text = strings.Map(func(ch rune) rune {
		if ch == '\n' || ch == '\t' {
			return ' '
		}
		if unicode.IsControl(ch) {
			return -1
		}
		return ch
	}, text)
	r.pending = strings.NewReader(text)
}

func (l *chatLoop) historyAction(name, arg string) error {
	db, err := store.Open(store.DefaultPath(home.Dir()))
	if err != nil {
		return err
	}
	defer db.Close()
	parent := l.env.SessionID
	points, err := db.EditPoints(parent)
	if err != nil {
		return err
	}
	var selection *promptSelection
	title := strings.TrimSpace(arg)
	if name == "rewind" {
		args := strings.Fields(arg)
		fork := len(args) > 0 && strings.EqualFold(args[0], "fork")
		if fork {
			args = args[1:]
		}
		if len(args) == 0 && !fork {
			if len(points) == 0 {
				fmt.Fprintln(l.c.Stdout, "  (._.) No earlier prompts to rewind to.")
				return nil
			}
			fmt.Fprintln(l.c.Stdout, "  ↺ Transcript — pick a prompt to edit")
			for i, p := range points {
				text := []rune(browseClean(strings.Join(strings.Fields(p.Text), " ")))
				if len(text) > 110 {
					text = append(text[:109], '…')
				}
				fmt.Fprintf(l.c.Stdout, "  %d. %s\n", i+1, string(text))
			}
			if l.editor == nil {
				fmt.Fprintln(l.c.Stdout, "  Usage: /rewind [N | fork N]")
				return nil
			}
			choice, e := l.editor.read("Prompt number or fork N ❯ ")
			if e != nil || strings.TrimSpace(choice) == "" {
				return nil
			}
			args = strings.Fields(choice)
			fork = strings.EqualFold(args[0], "fork")
			if fork {
				args = args[1:]
			}
		}
		if len(args) != 1 || strings.Trim(args[0], "0123456789") != "" {
			fmt.Fprintln(l.c.Stdout, "  Usage: /rewind [N | fork N]")
			return nil
		}
		n, e := strconv.Atoi(args[0])
		if len(points) == 0 {
			fmt.Fprintln(l.c.Stdout, "  (._.) No earlier prompts to rewind to.")
			return nil
		}
		if e != nil || n < 1 || n > len(points) {
			fmt.Fprintf(l.c.Stdout, "  (._.) No prompt %s — pick 1 to %d.\n", args[0], len(points))
			return nil
		}
		selection = &promptSelection{parent, n, points[n-1]}
		if !fork {
			l.edit = selection
			if l.editor != nil {
				l.editor.input.prefill(selection.point.Text)
			}
			fmt.Fprintf(l.c.Stdout, "  ↺ Editing prompt %d — Enter rewinds here and sends · /cancel cancels\n", n)
			return nil
		}
		title = ""
	} else {
		head, tail, _ := strings.Cut(title, " ")
		if strings.EqualFold(head, "--here") {
			title = strings.TrimSpace(tail)
		}
	}
	var stop *store.EditPoint
	if selection != nil {
		stop = &selection.point
	}
	child, err := db.BranchConversation(parent, l.env.MintSessionID(), title, stop)
	if err != nil {
		return fmt.Errorf("failed to create branch: %w", err)
	}
	l.state.ReleaseProcesses()
	l.state = tools.NewFiniteSessionState()
	l.env.SessionID, l.env.Title, l.persisted = child.ID, child.Title, true
	saveTerminalSession(l.crumb, child.ID)
	l.refresh()
	if selection != nil {
		fmt.Fprintf(l.c.Stdout, "  ⑂ Forked before prompt %d; the original session %s is unchanged. Edit the prompt below and press Enter to send.\n", selection.number, parent)
		if l.editor != nil {
			l.editor.input.prefill(selection.point.Text)
		}
		return nil
	}
	label := "user messages"
	if len(points) == 1 {
		label = "user message"
	}
	fmt.Fprintf(l.c.Stdout, "  ⑂ Branched session \"%s\" (%d %s)\n  Original session: %s\n  Branch session:   %s\n", browseClean(child.Title), len(points), label, parent, child.ID)
	return nil
}

func (l *chatLoop) beginEdit() (*store.DB, *store.ResumeTurn, error) {
	pick := l.edit
	if pick.session != l.env.SessionID {
		return nil, nil, store.ErrEditChanged
	}
	db, err := store.Open(store.DefaultPath(home.Dir()))
	if err != nil {
		return nil, nil, err
	}
	turn, err := db.BeginResumeTurn(pick.session)
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	count, err := turn.Rewind(store.RewindTarget{Selected: &pick.point, RowID: pick.point.Row, AllowEmpty: true, AllowDeep: true})
	if err != nil {
		turn.Release()
		db.Close()
		if errors.Is(err, store.ErrEditChanged) {
			l.edit = nil
		}
		return nil, nil, err
	}
	l.edit = nil
	fmt.Fprintf(l.c.Stdout, "  ↺ Rewound to prompt %d (%d message(s) archived); sending the edit.\n", pick.number, count)
	return db, turn, nil
}
