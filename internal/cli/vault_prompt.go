package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/tools"
	"golang.org/x/term"
)

// vaultPrompts owns the interactive CLI's masked credential cards. Values are
// returned only to the vault tool and never printed.
type vaultPrompts struct {
	c     *Ctx
	edit  *chatEditor
	input *bufio.Reader
}

func (p *vaultPrompts) prompt(method string, params map[string]any) (map[string]any, bool) {
	if method == "vault.save_login" {
		origin := fmt.Sprint(params["origin"])
		fmt.Fprintf(p.c.Stdout, "Save login for %s?\n", origin)
		identifier, ok := p.read("Identifier: ", false)
		if !ok {
			return nil, false
		}
		password, ok := p.read("Password (hidden): ", true)
		if !ok {
			return nil, false
		}
		return map[string]any{"identifier": identifier, "password": password}, true
	}
	if method == "vault.code" {
		site := fmt.Sprint(params["site"])
		fmt.Fprintf(p.c.Stdout, "Enter the one-time code shown by %s.\n", site)
		code, ok := p.read("Code (hidden): ", true)
		if !ok {
			return nil, false
		}
		return map[string]any{"code": code}, true
	}
	if method == "vault.unlock_prompt" {
		name := fmt.Sprint(params["display_name"])
		fmt.Fprintf(p.c.Stdout, "Unlock %s for this session.\n", name)
		password, ok := p.read("Master password (hidden): ", true)
		if !ok {
			return nil, false
		}
		return map[string]any{"password": password}, true
	}
	return nil, false
}

func (p *vaultPrompts) read(prompt string, hidden bool) (string, bool) {
	fmt.Fprint(p.c.Stdout, prompt)
	if f, ok := p.c.Stdin.(*os.File); ok && hidden && term.IsTerminal(int(f.Fd())) {
		value, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(p.c.Stdout)
		return strings.TrimRight(string(value), "\r\n"), err == nil
	}
	if p.edit != nil && !hidden {
		value, err := p.edit.read("")
		return strings.TrimRight(value, "\r\n"), err == nil
	}
	if p.input == nil {
		p.input = bufio.NewReader(p.c.Stdin)
	}
	value, err := p.input.ReadString('\n')
	if err != nil && err != io.EOF {
		return "", false
	}
	return strings.TrimRight(value, "\r\n"), true
}

func (p *vaultPrompts) approve(title, description string) (bool, bool) {
	fmt.Fprintf(p.c.Stdout, "%s\n%s\n", title, description)
	answer, ok := p.read("Approve? [y/N] ", false)
	if !ok {
		return false, false
	}
	answer = strings.ToLower(strings.TrimSpace(answer))
	if answer == "" {
		return true, false
	}
	return true, answer == "y" || answer == "yes"
}

func (p *vaultPrompts) clarify(questions []map[string]any) (tools.ClarifyReply, error) {
	if p.edit != nil {
		return p.edit.clarify(questions)
	}
	reply := tools.ClarifyReply{Answers: map[string]any{}, Outcome: "answered"}
	for _, question := range questions {
		answer, ok := p.read(fmt.Sprint(question["question"])+" ", false)
		if !ok {
			return reply, io.EOF
		}
		reply.Answers[fmt.Sprint(question["qid"])] = answer
	}
	return reply, nil
}
