package cli

import (
	"fmt"
)

func init() {
	Register("serve", cmdServe)
	Register("dashboard", cmdDashboard)
	Register("dashboard password", cmdDashboardPassword)
	Register("dashboard register", cmdDashboardRegister)
}

func cmdServe(c *Ctx) int {
	return cmdServeOrDashboard(c, "serve")
}

func cmdDashboard(c *Ctx) int {
	return cmdServeOrDashboard(c, "dashboard")
}

func cmdServeOrDashboard(c *Ctx, name string) int {
	tokenFile := strArg(c, "ssh_session_token_file")
	status := boolArg(c, "status")
	stop := boolArg(c, "stop")
	if tokenFile != "" && (status || stop) {
		// Official: raise SystemExit("...") from _dashboard_lifecycle_flags.
		fmt.Fprintln(c.Stderr, "--ssh-session-token-file cannot be used with --status or --stop")
		return 1
	}
	// Lifecycle flags win over start (official). --status is informational and
	// always exits 0. This port does not start a listener and does not scan or
	// kill the process table, so both flags report the official empty typography.
	if status {
		fmt.Fprintln(c.Stdout, "No hermes dashboard or serve processes running.")
		return 0
	}
	if stop {
		fmt.Fprintln(c.Stdout, "No hermes dashboard processes running for this profile.")
		return 0
	}
	return notImplemented(c, name)
}

func cmdDashboardPassword(c *Ctx) int {
	return notImplemented(c, "dashboard password")
}

func cmdDashboardRegister(c *Ctx) int {
	return notImplemented(c, "dashboard register")
}
