package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/agent"
	"github.com/syntrofic/hermes-agent-go/internal/argparse"
	"github.com/syntrofic/hermes-agent-go/internal/slash"
	"golang.org/x/term"
)

func init() {
	Register("", cmdRoot)
	Register("chat", cmdChat)
}

func cmdRoot(c *Ctx) int {
	if nsString(c.Args, "oneshot") == "" && useTUI(c) {
		return launchTUI(c, "")
	}
	if resumeRequested(c) {
		query := nsString(c.Args, "oneshot")
		return runResumedChat(c, query, query != "")
	}
	if q := nsString(c.Args, "oneshot"); q != "" {
		return runOneshot(c, q)
	}
	return runScriptableChat(c)
}

func cmdChat(c *Ctx) int {
	q, err := chatQuery(c)
	if err != nil {
		fmt.Fprintln(c.Stderr, "hermes:", err)
		return 1
	}
	if useTUI(c) {
		return launchTUI(c, q)
	}
	if resumeRequested(c) {
		finite := q != "" && (nsBool(c.Args, "oneshot_exit") || nsBool(c.Args, "quiet") || !stdoutIsTTY(c.Stdout))
		return runResumedChat(c, q, finite)
	}
	if q == "" {
		return runScriptableChat(c)
	}
	if !nsBool(c.Args, "oneshot_exit") && !nsBool(c.Args, "quiet") && stdoutIsTTY(c.Stdout) && stdinIsTTY(c.Stdin) {
		return runChatLoop(c, q, nil, false)
	}
	return runOneshot(c, q)
}

func runOneshot(c *Ctx, query string) int {
	if slash.LooksLikeSlashCommand(strings.TrimSpace(query)) {
		return runSlashQuery(c, query, nil)
	}
	return runSessionTurn(c, query, "")
}

func runSessionTurn(c *Ctx, query, id string) int {
	return agent.RunOneshot(context.Background(), c.Stdout, c.Stderr, turnOptions(c, query, id))
}
func turnOptions(c *Ctx, query, id string) agent.OneshotOpts {
	rawToolsets, toolsetsPresent := c.Args["toolsets"]
	toolsetsSet := toolsetsPresent && rawToolsets != nil
	return agent.OneshotOpts{
		ResumeID:    id,
		Query:       query,
		Model:       nsString(c.Args, "model"),
		Provider:    nsString(c.Args, "provider"),
		BaseURL:     nsString(c.Args, "base_url"),
		APIKey:      nsString(c.Args, "api_key"),
		Reasoning:   nsString(c.Args, "reasoning"),
		Toolsets:    nsString(c.Args, "toolsets"),
		ToolsetsSet: toolsetsSet,
		Checkpoints: nsBool(c.Args, "checkpoints"),
		Yolo:        nsBool(c.Args, "yolo"),
	}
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
