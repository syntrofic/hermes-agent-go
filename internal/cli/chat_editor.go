package cli

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/slash"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
	"golang.org/x/term"
)

type chatEditor struct {
	input *editReader
	fd    int
	out   io.Writer
	term  *term.Terminal
}

func newChatEditor(c *Ctx) *chatEditor {
	input := &editReader{input: c.Stdin.(*os.File)}
	rw := struct {
		io.Reader
		io.Writer
	}{input, c.Stdout}
	t := term.NewTerminal(rw, "")
	t.AutoCompleteCallback = completeChatCommand
	return &chatEditor{input: input, fd: int(c.Stdin.(*os.File).Fd()), out: c.Stdout, term: t}
}

// Keep the same editor for history and buffered paste, but restore cooked
// mode before every network turn, child process or slash command.
func (e *chatEditor) read(prompt string) (string, error) {
	old, err := term.MakeRaw(e.fd)
	if err != nil {
		return "", err
	}
	defer term.Restore(e.fd, old)
	if w, h, err := term.GetSize(e.fd); err == nil && w > 0 && h > 0 {
		_ = e.term.SetSize(w, h)
	}
	e.term.SetPrompt(prompt)
	e.term.SetBracketedPasteMode(true)
	defer e.term.SetBracketedPasteMode(false)
	line, err := e.term.ReadLine()
	if err == term.ErrPasteIndicator {
		err = nil
	}
	return line, err
}

func completeChatCommand(line string, pos int, key rune) (string, int, bool) {
	if key != '\t' || pos != len(line) || !strings.HasPrefix(line, "/") || strings.ContainsAny(line, " \t\n") {
		return "", 0, false
	}
	prefix := ""
	count := 0
	for _, cmd := range slash.Registry() {
		if cmd.GatewayOnly {
			continue
		}
		for _, name := range append([]string{cmd.Name}, cmd.Aliases...) {
			candidate := "/" + name
			if !strings.HasPrefix(candidate, line) {
				continue
			}
			if count == 0 {
				prefix = candidate
			}
			for !strings.HasPrefix(candidate, prefix) {
				prefix = prefix[:len(prefix)-1]
			}
			count++
		}
	}
	if count == 1 {
		prefix += " "
	}
	if len(prefix) <= len(line) {
		return "", 0, false
	}
	return prefix, len(prefix), true
}

func (e *chatEditor) confirm(command string) bool {
	answer, err := e.read("Run /" + command + "? [y/N] ")
	return err == nil && (strings.EqualFold(strings.TrimSpace(answer), "y") || strings.EqualFold(strings.TrimSpace(answer), "yes"))
}

func (e *chatEditor) clarify(questions []map[string]any) (tools.ClarifyReply, error) {
	reply := tools.ClarifyReply{Answers: map[string]any{}, Outcome: "answered"}
	for _, q := range questions {
		choices, _ := q["choices"].([]string)
		fmt.Fprintln(e.out, browseClean(fmt.Sprint(q["question"])))
		for i, choice := range choices {
			fmt.Fprintf(e.out, "  %d. %s\n", i+1, browseClean(choice))
		}
		text, err := e.read("❯ ")
		if err != nil {
			return reply, err
		}
		answer := func(raw string) string {
			raw = strings.TrimSpace(raw)
			if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= len(choices) {
				return choices[n-1]
			}
			return raw
		}
		id := fmt.Sprint(q["qid"])
		if q["multi_select"] == true {
			var items []string
			for _, v := range strings.Split(text, ",") {
				if a := answer(v); a != "" {
					items = append(items, a)
				}
			}
			reply.Answers[id] = items
		} else {
			reply.Answers[id] = answer(text)
		}
	}
	return reply, nil
}
