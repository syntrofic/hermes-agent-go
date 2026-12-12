// Package console runs the pinned, curated Hermes command set. It accepts
// arguments as data and never passes a command line to a shell.
package console

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/argparse"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

type Command struct {
	Usage, Summary, Short, Confirmation string
	Mutating                            bool
}

//go:embed commands.json
var spec []byte
var catalog struct {
	Commands map[string]Command
	Blocked  []string
	Pairs    map[string]string
}
var names []string

func init() {
	if err := json.Unmarshal(spec, &catalog); err != nil {
		panic(err)
	}
	for k := range catalog.Commands {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool { return catalog.Commands[names[i]].Usage < catalog.Commands[names[j]].Usage })
}

type Result struct {
	Status       string `json:"status"`
	Output       string `json:"output"`
	Command      string `json:"command"`
	Confirmation string `json:"confirmation_message"`
}
type Request struct {
	Path string
	Args []string
}
type Runner func(context.Context, string, Request) (string, error)
type Engine struct {
	Home    string
	Run     Runner
	Limit   int
	history []string
}

func Allowed(path string) (Command, bool) { cmd, ok := catalog.Commands[path]; return cmd, ok }

func resolve(words []string) (Request, error) {
	head := words[0]
	if strings.HasPrefix(head, "-") {
		return Request{}, fmt.Errorf("%s is not available in Hermes Console.", head)
	}
	for _, blocked := range catalog.Blocked {
		if blocked == head {
			return Request{}, fmt.Errorf("\x60hermes %s\x60 is not available in Hermes Console.", head)
		}
	}
	probe := strings.Join(words[:min(2, len(words))], " ")
	if reason := catalog.Pairs[probe]; reason != "" {
		return Request{}, errors.New(reason)
	}
	for size := min(len(words), 3); size > 0; size-- {
		path := strings.Join(words[:size], " ")
		if _, ok := Allowed(path); ok {
			return Request{path, words[size:]}, nil
		}
	}
	suffix := ""
	if guesses := argparse.GetCloseMatches(probe, names, 3, .45); len(guesses) > 0 {
		suffix = " Did you mean: " + strings.Join(guesses, ", ") + "?"
	}
	return Request{}, fmt.Errorf("Unsupported Hermes Console command: %s.%s", probe, suffix)
}
func help(subject []string) (string, error) {
	if len(subject) > 0 {
		req, err := resolve(subject)
		if err != nil {
			return "", err
		}
		c, _ := Allowed(req.Path)
		return c.Usage + "\n" + c.Summary, nil
	}
	var b strings.Builder
	b.WriteString("Hermes Console\n\nSupported commands:\n")
	for _, key := range names {
		c := catalog.Commands[key]
		marker := "  "
		if c.Mutating {
			marker = " *"
		}
		fmt.Fprintf(&b, "%s %-32s %s\n", marker, c.Usage, c.Short)
	}
	b.WriteString("\n* requires confirmation\nBuilt-ins: help, help <command>, history, clear, exit, quit")
	return b.String(), nil
}
func shell(line string, words []string) bool {
	if strings.Contains(line, "$(") || strings.ContainsAny(line, "\x60|<>;") {
		return true
	}
	for _, w := range words {
		if w == "&" || w == "&&" {
			return true
		}
	}
	return false
}
func (e *Engine) Execute(ctx context.Context, line string, confirmed bool) Result {
	raw := strings.TrimSpace(line)
	fail := func(msg string) Result { return Result{Status: "error", Output: strings.TrimSpace(msg), Command: raw} }
	res := Result{Status: "ok"}
	if raw == "" {
		return res
	}
	words, err := proc.ShlexSplit(raw)
	if err != nil {
		return fail("Could not parse command: " + err.Error())
	}
	if len(words) > 0 && words[0] == "hermes" {
		words = words[1:]
	}
	if len(words) == 0 {
		res.Output, _ = help(nil)
		return res
	}
	if shell(raw, words) {
		return fail("Hermes Console does not run shell syntax. Use one supported Hermes command at a time.")
	}
	switch words[0] {
	case "help":
		res.Output, err = help(strings.Fields(strings.Join(words[1:], " ")))
		if err != nil {
			res.Status = "error"
			res.Output = err.Error()
		}
	case "history":
		var rows []string
		for i, h := range e.history {
			rows = append(rows, fmt.Sprintf("%d: %s", i+1, h))
		}
		res.Output = strings.Join(rows, "\n")
		if len(rows) == 0 {
			res.Output = "No history yet."
		}
	case "clear":
		res.Status = "clear"
		res.Output = "\x1b[2J\x1b[H"
	case "exit", "quit":
		res.Status = "exit"
	default:
		req, err := resolve(words)
		if err != nil {
			return fail(err.Error())
		}
		cmd, _ := Allowed(req.Path)
		if cmd.Mutating && !confirmed {
			prompt := cmd.Confirmation
			if prompt == "" {
				prompt = "Run \x60" + cmd.Usage + "\x60?"
			}
			return Result{Status: "confirm_required", Command: raw, Confirmation: prompt}
		}
		if e.Run == nil {
			return fail("Console command runner is unavailable.")
		}
		out, err := e.Run(ctx, e.Home, req)
		if err != nil {
			return fail(err.Error())
		}
		if ctx.Err() != nil {
			return fail(ctx.Err().Error())
		}
		out = strings.TrimRightFunc(out, unicode.IsSpace)
		limit := e.Limit
		if limit <= 0 {
			limit = 20000
		}
		if n := utf8.RuneCountInString(out); n > limit {
			out = fmt.Sprintf("%s\n... output truncated (%d bytes omitted)", string([]rune(out)[:limit]), n-limit)
		}
		res.Command = raw
		res.Output = out
	}
	if raw != "history" && raw != "clear" {
		e.history = append(e.history, raw)
	}
	return res
}
