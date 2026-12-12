package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/learning"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"golang.org/x/term"
)

func init() {
	for _, path := range []string{"journey", "journey list", "journey edit", "journey delete"} {
		Register(path, cmdJourney)
	}
}

func cmdJourney(c *Ctx) int {
	action := strArg(c, "journey_action")
	if action == "edit" || action == "delete" {
		return changeJourney(c, action)
	}
	graph := learning.Build(home.Dir())
	f, ok := c.Stdout.(*os.File)
	tty := ok && term.IsTerminal(int(f.Fd()))
	color := !boolArg(c, "no_color") && (boolArg(c, "force_color") || tty && os.Getenv("NO_COLOR") == "")
	if action == "list" {
		fmt.Fprint(c.Stdout, graph.List(color))
		return 0
	}
	if boolArg(c, "json") {
		enc := json.NewEncoder(c.Stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		if err := enc.Encode(graph); err != nil {
			fmt.Fprintln(c.Stderr, err)
			return 1
		}
		return 0
	}
	w, h := 90, 30
	if tty {
		if cols, rows, e := term.GetSize(int(f.Fd())); e == nil {
			w, h = cols, rows
		}
	}
	if v, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && v > 0 {
		w = v
	}
	if v, err := strconv.Atoi(os.Getenv("LINES")); err == nil && v > 0 {
		h = v
	}
	w, h = intArg(c, "width", w), intArg(c, "height", h)
	if boolArg(c, "play") && tty && len(graph.Nodes) > 0 {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
		fps := min(60, max(1, intArg(c, "fps", 12)))
		tick := time.NewTicker(time.Second / time.Duration(fps))
		defer tick.Stop()
		lines := 0
		for i := 0; i < 42; i++ {
			frame := graph.Frame(w, h, float64(i)/41, color)
			if lines > 0 {
				fmt.Fprintf(c.Stdout, "\x1b[%dA\r\x1b[J", lines)
			}
			fmt.Fprint(c.Stdout, frame)
			lines = strings.Count(frame, "\n")
			select {
			case <-ctx.Done():
				fmt.Fprintln(c.Stdout, "interrupted")
				return 130
			case <-tick.C:
			}
		}
		return 0
	}
	reveal := floatArg(c, "reveal", 1)
	if reveal == 0 || boolArg(c, "play") {
		reveal = 1
	}
	fmt.Fprint(c.Stdout, graph.Frame(w, h, reveal, color))
	return 0
}

func changeJourney(c *Ctx, action string) int {
	dir, id := home.Dir(), strArg(c, "node")
	fail := func(err error) int { fmt.Fprintln(c.Stdout, "  "+err.Error()); return 1 }
	node, err := learning.Lookup(dir, id)
	if err != nil {
		return fail(err)
	}
	var content *string
	if action == "delete" {
		if !boolArg(c, "yes") {
			fmt.Fprintf(c.Stdout, "  Delete '%s'? [y/N] ", browseClean(node.Label))
			line, err := bufio.NewReader(c.Stdin).ReadString('\n')
			if err != nil && line == "" {
				fmt.Fprintln(c.Stdout)
			}
			answer := strings.ToLower(strings.TrimSpace(line))
			if answer != "y" && answer != "yes" {
				fmt.Fprintln(c.Stdout, "  aborted")
				return 1
			}
		}
	} else {
		text, err := editJourney(c, node)
		if err != nil {
			fmt.Fprintln(c.Stdout, "  editor failed: "+err.Error())
		}
		if err != nil || strings.TrimSpace(text) == strings.TrimSpace(node.Content) {
			fmt.Fprintln(c.Stdout, "  no changes")
			return 0
		}
		content = &text
	}
	message, err := learning.Mutate(dir, id, content)
	if err != nil {
		return fail(err)
	}
	fmt.Fprintln(c.Stdout, "  "+message)
	return 0
}

func editJourney(c *Ctx, node learning.Detail) (string, error) {
	suffix := ".txt"
	if node.Kind == "skill" {
		suffix = ".md"
	}
	f, err := os.CreateTemp("", "hermes-journey-*"+suffix)
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(node.Content)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return "", err
	}
	editor := os.Getenv("EDITOR")
	if editor == "" {
		editor = os.Getenv("VISUAL")
	}
	if editor == "" {
		editor = "vi"
	}
	args, err := proc.ShlexSplit(editor)
	if err != nil {
		return "", err
	}
	if len(args) == 0 {
		return "", fmt.Errorf("empty editor command")
	}
	cmd := exec.Command(args[0], append(args[1:], f.Name())...)
	cmd.Stdin = c.Stdin
	cmd.Stdout = c.Stdout
	cmd.Stderr = c.Stderr
	if err := cmd.Run(); err != nil {
		return "", err
	}
	data, err := os.ReadFile(f.Name())
	return strings.TrimPrefix(string(data), "\ufeff"), err
}

// Parse slash arguments with the CLI's own spec. Restrict dispatch to this
// handler so slash arguments cannot select a different top-level command.
func slashJourney(c *Ctx, raw string) string {
	argv, err := proc.ShlexSplit(raw)
	if err != nil {
		return err.Error()
	}
	root, err := Root()
	if err != nil {
		return err.Error()
	}
	argv = append([]string{"journey"}, argv...)
	args, pe := root.Parse(argv)
	if pe != nil {
		return pe.Stdout + pe.Stderr
	}
	var out bytes.Buffer
	sub := &Ctx{Args: args, Argv: argv, Stdin: c.Stdin, Stdout: &out, Stderr: &out}
	if strArg(sub, "journey_action") == "delete" || strArg(sub, "journey_action") == "edit" || boolArg(sub, "play") {
		sub.Stdout = c.Stdout
		sub.Stderr = c.Stderr
	}
	cmdJourney(sub)
	return out.String()
}
