package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() {
	Register("gateway install", cmdGatewayInstall)
	Register("gateway uninstall", cmdGatewayUninstall)
	Register("gateway start", cmdGatewayStart)
	Register("gateway stop", cmdGatewayStop)
	Register("gateway restart", cmdGatewayRestart)
	Register("gateway setup", cmdGatewaySetup)
}

func cmdGatewayInstall(c *Ctx) int   { return gatewayLifecycle(c, "install") }
func cmdGatewayUninstall(c *Ctx) int { return gatewayLifecycle(c, "uninstall") }
func cmdGatewayStart(c *Ctx) int     { return gatewayLifecycle(c, "start") }
func cmdGatewayStop(c *Ctx) int      { return gatewayLifecycle(c, "stop") }
func cmdGatewayRestart(c *Ctx) int   { return gatewayLifecycle(c, "restart") }

func gatewayManaged(c *Ctx, action string) bool {
	manager := setupManagedSystem()
	if manager == "" {
		return false
	}
	fmt.Fprintf(c.Stderr, "Cannot %s: this Hermes installation is managed by %s.\nUse your package manager to upgrade or reinstall Hermes.\n", action, manager)
	return true
}

func gatewayMayInterrupt(c *Ctx, verb, dir string) bool {
	if boolArg(c, "interrupt") {
		return true
	}
	path := filepath.Join(dir, "gateway_state.json")
	stat, err := os.Stat(path)
	if err != nil || time.Since(stat.ModTime()) > 2*time.Minute || !gateway.ProbeHome(dir).Running {
		return true
	}
	state, _ := readJSONFile(path).(*pyval.Map)
	if state == nil {
		return true
	}
	count, _ := strconv.Atoi(authString(state, "active_agents"))
	work, _ := state.M["active_work"].([]any)
	if count <= 0 && len(work) == 0 {
		return true
	}
	fmt.Fprintf(c.Stderr, "Gateway has live work (%d active agents, %d active jobs).\n", count, len(work))
	if !interactive(c) {
		fmt.Fprintf(c.Stderr, "Run `hermes gateway %s --interrupt` to interrupt this work.\n", verb)
		return false
	}
	yes, ok := setupConfirm(c, "Interrupt live work and "+verb+" the gateway?", false)
	return ok && yes
}

func gatewayInstallOptions(c *Ctx, manager *gateway.Supervisor) (gateway.InstallOptions, bool) {
	opts := gateway.InstallOptions{Force: boolArg(c, "force"), ForceUnitPath: boolArg(c, "force_unit_path"), IfMissing: boolArg(c, "if_missing"), RunAsUser: strArg(c, "run_as_user")}
	flag := func(key, title string) (bool, bool) {
		if value, ok := c.Args[key].(bool); ok {
			return value, true
		}
		if manager.Platform == "linux" && interactive(c) {
			return setupConfirm(c, title, true)
		}
		return true, true
	}
	var ok bool
	opts.StartNow, ok = flag("start_now", "Start the gateway now after installing the service?")
	if !ok {
		return opts, false
	}
	opts.StartOnLogin, ok = flag("start_on_login", "Start the gateway automatically on login/boot with systemd?")
	return opts, ok
}

func gatewayLifecycle(c *Ctx, verb string) int {
	if (verb == "install" || verb == "uninstall") && gatewayManaged(c, verb+" gateway service") {
		return 0
	}
	if (verb == "stop" || verb == "restart" || verb == "uninstall") && strings.EqualFold(os.Getenv("HERMES_GATEWAY"), "1") {
		fmt.Fprintf(c.Stderr, "Run `hermes gateway %s` from outside the gateway.\n", verb)
		return 1
	}
	all := boolArg(c, "all")
	dir := home.Dir()
	if all {
		dir = home.DefaultRoot()
	}
	if !all && cronServedByMultiplexer(gateway.ActiveProfileName()) {
		if verb == "stop" || (!boolArg(c, "force") && (verb == "start" || verb == "install" || verb == "restart")) {
			fmt.Fprintln(c.Stderr, "This profile is served by the default multiplexer. Manage the gateway from the default profile.")
			return 1
		}
	}
	manager := gatewayManager(boolArg(c, "system"))
	if all {
		manager.ProfileHome = dir
	}
	if all && liveDefaultMultiplexer() && verb == "start" && !boolArg(c, "force") {
		fmt.Fprintln(c.Stdout, "✓ The host gateway is already running")
		return 0
	}
	if verb == "stop" || verb == "restart" || verb == "uninstall" {
		if !gatewayMayInterrupt(c, verb, dir) {
			return 1
		}
	}
	var opts gateway.InstallOptions
	if verb == "install" {
		if boolArg(c, "if_missing") && manager.Inspect().Installed {
			return 0
		}
		var ok bool
		opts, ok = gatewayInstallOptions(c, manager)
		if !ok {
			return 1
		}
	}
	if !manager.System && (verb == "stop" || verb == "restart") && !manager.Inspect().Installed {
		running, err := gateway.StopManual(dir, 10*time.Second)
		if err != nil {
			return authFailure(c, err)
		}
		if verb == "stop" {
			if running {
				fmt.Fprintln(c.Stdout, "✓ Stopped gateway for this profile")
			} else {
				fmt.Fprintln(c.Stdout, "✗ No gateway processes found")
			}
			return 0
		}
		if boolArg(c, "detach") {
			verdict := gatewayattach.EnsureRuntime(dir, 60*time.Second, false)
			if gatewayattach.EnsureExitCode(verdict) != 0 {
				fmt.Fprintln(c.Stderr, "Unable to start a detached gateway.")
				return 1
			}
			fmt.Fprintln(c.Stdout, "✓ Gateway restarted in the background")
			return 0
		}
		if all && dir != home.Dir() {
			fmt.Fprintln(c.Stderr, "Restart the host gateway from the default profile.")
			return 1
		}
		return cmdGatewayRun(c)
	}
	err := manager.Command(c.Stdout, verb, opts)
	if errors.Is(err, gateway.ErrNotInstalled) {
		suffix := ""
		if manager.System {
			suffix = " --system"
		}
		fmt.Fprintf(c.Stdout, "✗ Gateway service is not installed\n  Run: hermes gateway install%s\n", suffix)
		return 1
	}
	if err != nil {
		return authFailure(c, err)
	}
	return 0
}

func cmdGatewaySetup(c *Ctx) int {
	if gatewayManaged(c, "run gateway setup") {
		return 0
	}
	fmt.Fprint(c.Stdout, "\n┌─────────────────────────────────────────────────────────┐\n│             ☤ Gateway Setup                            │\n├─────────────────────────────────────────────────────────┤\n│  Configure messaging platforms and the gateway service. │\n│  Press Ctrl+C at any time to exit.                     │\n└─────────────────────────────────────────────────────────┘\n\n")
	manager := gatewayManager(false)
	info := manager.Inspect()
	switch {
	case info.Running:
		cliPrintSuccess(c.Stdout, "Gateway service is installed and running.")
	case info.Installed:
		cliPrintWarning(c.Stdout, "Gateway service is installed but not running.")
	default:
		cliPrintInfo(c.Stdout, "Gateway service is not installed yet.")
		cliPrintInfo(c.Stdout, "You'll be offered to install it after configuring platforms.")
	}
	if !interactive(c) {
		fmt.Fprintln(c.Stdout)
		if len(gateway.ConnectedLabels()) == 0 {
			cliPrintInfo(c.Stdout, "No platforms configured. Run 'hermes gateway setup' when ready.")
		}
		return 0
	}
	if info.Installed && !info.Running {
		if yes, ok := setupConfirm(c, "Start it now?", false); ok && yes {
			if rc := cmdGatewayStart(c); rc != 0 {
				return rc
			}
		}
	}
	for {
		yes, ok := setupConfirm(c, "Configure a messaging platform?", false)
		if !ok {
			return 1
		}
		if !yes {
			break
		}
		if err := home.EnsureSkeleton(); err != nil {
			return authFailure(c, err)
		}
		if rc := runSetupSection(c, "gateway"); rc != 0 {
			return rc
		}
	}
	if len(gateway.ConnectedLabels()) == 0 {
		cliPrintInfo(c.Stdout, "No platforms configured. Run 'hermes gateway setup' when ready.")
		return 0
	}
	if !info.Installed {
		if yes, ok := setupConfirm(c, "Install the gateway service?", false); ok && yes {
			now, ok := setupConfirm(c, "Start the gateway now?", true)
			if !ok {
				return 1
			}
			onLogin, ok := setupConfirm(c, "Start the gateway automatically on login/boot?", true)
			if !ok {
				return 1
			}
			c.Args["start_now"] = now
			c.Args["start_on_login"] = onLogin
			return cmdGatewayInstall(c)
		}
	}
	return 0
}
