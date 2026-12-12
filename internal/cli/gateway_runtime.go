package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/clipboard"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/cron"
	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// Main is used by cmd/hermes. Ink calls its configured interpreter with
// a fixed helper path. Handle that protocol here without executing Python.
func Main(argv []string) int {
	if len(argv) == 2 && argv[0] == "cron" && argv[1] == "worker-exec" && os.Getenv("HERMES_SESSION_SOURCE") == "cron" {
		return cron.ExecuteClaimed(context.Background(), os.Stdin, os.Stdout)
	}
	if len(argv) > 0 && argv[0] == "kanban" {
		if code, handled := kanbanWorkerMain(argv); handled {
			return code
		}
	}
	if len(argv) == 1 && argv[0] == "--print-runtime-command" {
		exe, err := os.Executable()
		if err != nil || json.NewEncoder(os.Stdout).Encode([]string{exe}) != nil {
			return 1
		}
		return 0
	}
	if gatewayattach.IsDesktopBridge(argv) {
		return gatewayattach.DesktopBridge(os.Stdin, os.Stdout)
	}
	if len(argv) == 1 && argv[0] == "__console_request__" {
		return consoleWorker()
	}
	if len(argv) > 0 && os.Getenv("HERMES_TUI_DIR") != "" {
		root := os.Getenv("HERMES_TUI_DIR")
		script := filepath.Clean(argv[0])
		if script == filepath.Join(root, "dist", "scripts", "clipboard_image.py") || script == filepath.Join(root, "scripts", "clipboard_image.py") {
			if len(argv) != 2 {
				return 2
			}
			if err := json.NewEncoder(os.Stdout).Encode(clipboard.Save(argv[1])); err != nil {
				return 1
			}
			return 0
		}
		if script == filepath.Join(root, "dist", "scripts", "gateway_bootstrap.py") || script == filepath.Join(root, "scripts", "gateway_bootstrap.py") {
			if len(argv) > 2 || len(argv) == 2 && argv[1] != "--start" && argv[1] != "--recover" {
				return 2
			}
			b, err := gatewayattach.RunBootstrap(home.Dir(), len(argv) == 2 && argv[1] == "--start", len(argv) == 2 && argv[1] == "--recover")
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
			if err = json.NewEncoder(os.Stdout).Encode(b); err != nil {
				return 1
			}
			return 0
		}
	}
	return Run(argv, os.Stdout, os.Stderr)
}

func init() {
	Register("gateway run", cmdGatewayRun)
	Register("gateway ensure", cmdGatewayEnsure)
}

func cmdGatewayEnsure(c *Ctx) int {
	raw := strArg(c, "timeout")
	if raw == "" {
		raw = "60"
	}
	d, ok := gatewayattach.ParseTimeoutSeconds(raw)
	if !ok {
		return emitAttachJSON(c, gatewayattach.InvalidInvocationPayload(), 2)
	}
	verdict := gatewayattach.EnsureRuntime(home.Dir(), d, false)
	return emitAttachJSON(c, gatewayattach.VerdictPayload(verdict), gatewayattach.EnsureExitCode(verdict))
}

func cmdGatewayRun(c *Ctx) int {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()
	var idle time.Duration
	if boolArg(c, "idle_exit") {
		idle = 600 * time.Second
		if cfg, err := config.Load(home.ConfigPath()); err == nil {
			if value, ok := config.GetNested(cfg, []string{"gateway", "unmanaged_idle_exit_seconds"}); ok {
				if n, e := strconv.ParseInt(fmt.Sprint(value), 10, 32); e == nil && n >= 0 {
					idle = time.Duration(n) * time.Second
				}
			}
		}
	}
	if boolArg(c, "replace") {
		if _, err := gateway.StopManual(home.Dir(), 10*time.Second); err != nil {
			fmt.Fprintf(c.Stderr, "hermes gateway run: %v\n", err)
			return 1
		}
	}
	owner, err := gatewayattach.StartRuntime(home.Dir())
	if err != nil {
		fmt.Fprintf(c.Stderr, "hermes gateway run: %v\n", err)
		return 1
	}
	defer owner.Stop()
	release, err := gateway.PublishOwner(home.Dir())
	if err != nil {
		fmt.Fprintf(c.Stderr, "hermes gateway run: %v\n", err)
		return 1
	}
	defer release()
	go sweepDebugPastes(ctx, time.Hour, debugClient.Sweep)
	owner.Wait(ctx, idle)
	return 0
}

func sweepDebugPastes(ctx context.Context, interval time.Duration, sweep func()) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sweep()
		}
	}
}
