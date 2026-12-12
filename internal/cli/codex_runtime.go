package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/codexruntime"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

func init() {
	Register("codex-runtime", func(c *Ctx) int { return platformHelp(c, 0, "codex-runtime") })
	Register("codex-runtime migrate", cmdCodexRuntimeMigrate)
}

func codexStdio(argv []string, out, stderr io.Writer) (int, bool) {
	if len(argv) != 1 || argv[0] != codexruntime.StdioArg {
		return 0, false
	}
	in := runStdin
	if in == nil {
		in = os.Stdin
	}
	return codexruntime.Serve(in, out, stderr), true
}

func cmdCodexRuntimeMigrate(c *Ctx) int {
	root := strings.TrimSpace(os.Getenv("CODEX_HOME"))
	if root == "" {
		root = filepath.Join(userHome(), ".codex")
	} else {
		root = expandUser(root)
	}
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(c.Stderr, "Error:", err)
		return 1
	}
	cfg, err := config.Load(home.ConfigPath())
	if err != nil {
		fmt.Fprintln(c.Stderr, "Error:", err)
		return 1
	}
	result := codexruntime.Migrate(context.Background(), cfg, root, exe, boolArg(c, "dry_run"))
	if boolArg(c, "json") {
		fmt.Fprint(c.Stdout, result.JSON())
	} else {
		fmt.Fprintln(c.Stdout, result.Summary())
	}
	if len(result.Errors) > 0 {
		return 1
	}
	return 0
}
