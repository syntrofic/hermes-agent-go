package cli

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/argparse"
	"github.com/syntrofic/hermes-agent-go/internal/version"
)

// Ctx is passed to command handlers.
type Ctx struct {
	Args   argparse.Namespace
	Argv   []string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// Handler runs one command and returns the process exit code.
type Handler func(*Ctx) int

var handlers = map[string]Handler{}

// runStdin, when set, overrides os.Stdin for Run (tests).
var runStdin io.Reader

// Register binds a handler to a command path such as "config show" ("" = no subcommand).
func Register(path string, h Handler) { handlers[path] = h }

// commandPath rebuilds "a b c" from the parsed namespace using the spec tree.
func commandPath(root *argparse.Parser, argv []string, ns argparse.Namespace) string {
	// hooks revoke uses a positional argument named "command" which can
	// overwrite the root command, even when it names another valid subparser.
	if action, ok := ns["hooks_action"].(string); ok && action != "" {
		switch action {
		case "revoke", "remove", "rm":
			return "hooks revoke"
		}
	}
	var parts []string
	cur := root
	for {
		var sub *argparse.Action
		for _, a := range cur.Actions {
			if a.Kind == "_SubParsersAction" {
				sub = a
			}
		}
		if sub == nil || sub.Dest == argparse.SuppressStr {
			break
		}
		name, _ := ns[sub.Dest].(string)
		if name == "" {
			break
		}
		next := sub.Subparser(name)
		if next == nil {
			break
		}
		parts = append(parts, next.Name)
		cur = next
	}
	return strings.Join(parts, " ")
}

// Run is the process entry point; returns the exit code.
func init() {
	argparse.CommandHint = func(prog, value string) (string, string) {
		return memoryPluginInstallHint(prog, value), movedCommandHint(prog, value)
	}
}

func Run(argv []string, stdout, stderr io.Writer) int {
	if code, handled := codexStdio(argv, stdout, stderr); handled {
		return code
	}
	root, err := Root()
	if err != nil {
		fmt.Fprintln(stderr, "hermes: internal error:", err)
		return 1
	}
	original := argv
	argv, perr := ApplyProfileOverride(argv, root)
	if perr != nil {
		if e, ok := perr.(*configExit); ok {
			io.WriteString(stdout, e.stdout)
			io.WriteString(stderr, e.stderr)
			return e.code
		}
		fmt.Fprintln(stderr, "Error:", perr)
		return 1
	}
	if code, handled := importAgentPluginCommand(argv, stdout, stderr); handled {
		return code
	}
	ns, ee := root.Parse(argv)
	if ee != nil {
		io.WriteString(stdout, ee.Stdout)
		io.WriteString(stderr, ee.Stderr)
		return ee.Code
	}
	if v, _ := ns["version"].(bool); v {
		return runVersion(&Ctx{Args: ns, Argv: argv, Stdout: stdout, Stderr: stderr})
	}
	path := commandPath(root, argv, ns)
	if path == "desktop" {
		if name, _, _, _ := ScanProfileFlag(original, root); name != "" {
			ns["_desktop_explicit_profile"] = name
		}
	}
	stdin := runStdin
	if stdin == nil {
		stdin = os.Stdin
	}
	ctx := &Ctx{Args: ns, Argv: argv, Stdin: stdin, Stdout: stdout, Stderr: stderr}
	if h, ok := handlers[path]; ok {
		return h(ctx)
	}
	return notImplemented(ctx, path)
}

// notImplemented is the exit path for commands not ported yet (see PARITY.md).
func notImplemented(c *Ctx, path string) int {
	name := "hermes"
	if path != "" {
		name += " " + path
	}
	fmt.Fprintf(c.Stderr, "%s: not implemented yet in hermes-agent-go (see PARITY.md)\n", name)
	return 70
}

func runVersion(c *Ctx) int {
	exe, _ := os.Executable()
	fmt.Fprintln(c.Stdout, version.Line())
	fmt.Fprintf(c.Stdout, "Install directory: %s\n", exe)
	fmt.Fprintln(c.Stdout, "Install method: binary")
	fmt.Fprintf(c.Stdout, "Go: %s\n", strings.TrimPrefix(runtime.Version(), "go"))
	return 0
}
