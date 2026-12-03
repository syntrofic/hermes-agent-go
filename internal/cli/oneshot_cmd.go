package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/agent"
	"github.com/syntrofic/hermes-agent-go/internal/argparse"
	"golang.org/x/term"
)

func init() {
	Register("", cmdRoot)
	Register("chat", cmdChat)
}

func cmdRoot(c *Ctx) int {
	if q := nsString(c.Args, "oneshot"); q != "" {
		return runOneshot(c, q)
	}
	return notImplemented(c, "")
}

func cmdChat(c *Ctx) int {
	q, err := chatQuery(c)
	if err != nil {
		fmt.Fprintln(c.Stderr, "hermes:", err)
		return 1
	}
	if q == "" {
		return notImplemented(c, "chat")
	}
	oneshot := nsBool(c.Args, "oneshot_exit") || nsBool(c.Args, "quiet") || !stdoutIsTTY(c.Stdout)
	if !oneshot {
		// Interactive chat (TTY + -q without --oneshot/-Q) is P4 long-tail.
		return notImplemented(c, "chat")
	}
	return runOneshot(c, q)
}

func runOneshot(c *Ctx, query string) int {
	return agent.RunOneshot(context.Background(), c.Stdout, c.Stderr, agent.OneshotOpts{
		Query:     query,
		Model:     nsString(c.Args, "model"),
		BaseURL:   nsString(c.Args, "base_url"),
		APIKey:    nsString(c.Args, "api_key"),
		Reasoning: nsString(c.Args, "reasoning"),
	})
}

func chatQuery(c *Ctx) (string, error) {
	if q := nsString(c.Args, "query"); q != "" {
		return q, nil
	}
	path := nsString(c.Args, "query_file")
	if path == "" {
		return "", nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(b), "\n"), nil
}

func nsString(ns argparse.Namespace, key string) string {
	v, ok := ns[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}

func nsBool(ns argparse.Namespace, key string) bool {
	v, ok := ns[key]
	if !ok || v == nil {
		return false
	}
	b, ok := v.(bool)
	return ok && b
}

func stdoutIsTTY(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	return term.IsTerminal(int(f.Fd()))
}
