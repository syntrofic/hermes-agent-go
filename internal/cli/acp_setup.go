package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// ModelSetup, when non-nil, is the official `hermes model` step run by
// `hermes acp --setup`. Lane 02 owns that command and should assign this
// hook when it lands. A nil hook is not treated as success.
var ModelSetup func(*Ctx) int

// official typography of hermes_cli.main._require_tty("model").
const modelRequiresTTY = "Error: 'hermes model' requires an interactive terminal.\n" +
	"It cannot be run through a pipe or non-interactive subprocess.\n" +
	"Run it directly in your terminal instead.\n"

// official typography of acp_adapter.entry._run_setup's input() prompt.
const browserToolsPrompt = "\nInstall browser tools? Downloads the pinned Chromium through PM. [y/N] "

// ensureChromium is official pm.ensure("chromium", explicit=True). Tests replace it.
var ensureChromium = EnsureChromium

// interactive reports whether stdin and stdout are TTYs, matching
// _require_tty (both must be terminals). Tests replace it.
var interactive = defaultInteractive

func defaultInteractive(c *Ctx) bool {
	return readerIsTTY(c.Stdin) && stdoutIsTTY(c.Stdout)
}

func readerIsTTY(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	return term.IsTerminal(int(f.Fd()))
}

func cmdACPSetup(c *Ctx) int {
	if ModelSetup != nil {
		if code := ModelSetup(c); code != 0 {
			return code
		}
	} else if !interactive(c) {
		fmt.Fprint(c.Stderr, modelRequiresTTY)
		return 1
	} else {
		// Honest incomplete path: do not fake a successful model step and
		// do not fall back to the exit-70 "not implemented yet" stub.
		fmt.Fprintln(c.Stderr, "hermes acp --setup: waiting for `hermes model` (lane 02); provider/model setup is not available yet")
		return 1
	}
	if !interactive(c) {
		return 0
	}
	fmt.Fprint(c.Stdout, browserToolsPrompt)
	line, err := readPromptLine(c.Stdin)
	if err != nil {
		return 0
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return cmdACPSetupBrowser(c)
	default:
		return 0
	}
}

func cmdACPSetupBrowser(c *Ctx) int {
	// Official _run_setup_browser accepts --yes / assume_yes but does not
	// consult it; the flag is already parsed by the shared CLI.
	if err := ensureChromium(); err != nil {
		fmt.Fprintf(c.Stderr, "Browser setup failed: %s\n", err)
		return 1
	}
	return 0
}

func readPromptLine(r io.Reader) (string, error) {
	s, err := bufio.NewReader(r).ReadString('\n')
	if err != nil && s == "" {
		return "", err
	}
	return s, nil
}
