package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

var migrationBackendPIDs = proc.PeerPIDs

// Use only the executable and subcommand of a running backend. Dashboard
// arguments may include access tokens or passwords.
func gatewayBackendRows() []any {
	rows := []any{}
	for _, pid := range migrationBackendPIDs() {
		args := proc.ProcessArgv(pid)
		if len(args) < 2 {
			continue
		}
		switch filepath.Base(args[0]) {
		case "hermes", "hermes-go", "hermes-agent-go":
		default:
			continue
		}
		at := 1
		if args[1] == "-p" || args[1] == "--profile" {
			at = 3
		}
		if at >= len(args) || (args[at] != "serve" && args[at] != "dashboard") {
			continue
		}
		dir := proc.ProcessEnv(pid, "HERMES_HOME")
		if dir == "" {
			if h := proc.ProcessEnv(pid, "HOME"); h != "" {
				dir = filepath.Join(h, ".hermes")
			}
		}
		if at == 3 && args[2] != "default" && home.ProfileIDRe.MatchString(args[2]) {
			dir = filepath.Join(dir, "profiles", args[2])
		}
		rows = append(rows, peerObject("supervisor", "unknown", "running", true, "pid", int64(pid), "argv", []any{args[0], args[at]}, "unit", nil, "scope", nil, "unit_path", nil, "state", nil, "hermes_home", dir, "this_home", dir == home.Dir(), "not_applied", "Report only: changes no service.", "notes", []any{"Its supervisor could not be identified."}))
	}
	for _, system := range []bool{false, true} {
		manager := gatewayManager(system)
		if system && manager.Platform != "linux" {
			continue
		}
		entries, _ := os.ReadDir(manager.UnitDir)
		for _, entry := range entries {
			name := entry.Name()
			if !entry.Type().IsRegular() || !(strings.HasPrefix(name, "hermes-serve") || strings.HasPrefix(name, "hermes-dashboard") || strings.HasPrefix(name, "hermes-backend") || strings.HasPrefix(name, "ai.hermes.dashboard") || strings.HasPrefix(name, "ai.hermes.serve")) {
				continue
			}
			supervisor, scope := "systemd", "user"
			if system {
				scope = "system"
			}
			if manager.Platform == "darwin" {
				supervisor, scope = "launchd", "gui"
			}
			if supervisor == "launchd" && !strings.HasSuffix(name, ".plist") || supervisor == "systemd" && !strings.HasSuffix(name, ".service") {
				continue
			}
			path := filepath.Join(manager.UnitDir, name)
			rows = append(rows, peerObject("supervisor", supervisor, "running", false, "pid", nil, "argv", []any{}, "unit", name, "scope", scope, "unit_path", path, "state", "installed", "hermes_home", nil, "this_home", nil, "not_applied", "Report only: changes no service.", "notes", []any{"Unit file found; active state and owner unverified."}))
		}
	}
	return rows
}

func cmdGatewayBackends(c *Ctx) int {
	if boolArg(c, "status") {
		return gatewayBackendStatus(c)
	}
	if boolArg(c, "restore") {
		path := filepath.Join(home.Dir(), "backend_migration.json")
		if _, err := os.Stat(path); os.IsNotExist(err) {
			fmt.Fprintf(c.Stdout, "✗ Nothing to restore: no migration recorded (%s).\n", path)
		} else {
			fmt.Fprintln(c.Stderr, "✗ Restoring a backend requires the migration runtime. No services were changed.")
		}
		return 1
	}
	rows := gatewayBackendRows()
	apply := boolArg(c, "apply")
	if boolArg(c, "json") {
		report := peerObject("applied", false, "backends", rows)
		if apply {
			report.Set("dry_run", boolArg(c, "dry_run"))
			report.Set("steps", []any{})
			report.Set("message", "Backend migration requires a compatible gateway webapp runtime. No services were changed.")
		}
		fmt.Fprintln(c.Stdout, pyJSONIndent2(report))
	} else {
		fmt.Fprint(c.Stdout, "Serve/dashboard background services (report only; nothing was changed)\n\n")
		if len(rows) == 0 {
			fmt.Fprintln(c.Stdout, "  No running or enabled hermes serve / hermes dashboard backend found.")
		}
		for _, raw := range rows {
			item := raw.(*pyval.Map)
			where := authString(item, "supervisor")
			if unit := authString(item, "unit"); unit != "" {
				where += " " + unit + " (" + authString(item, "scope") + ")"
			}
			state := "not running"
			if item.M["running"] == true {
				state = "PID " + authString(item, "pid")
			}
			fmt.Fprintf(c.Stdout, "• %s: %s\n", peerDisplay(where), state)
			if args := item.M["argv"].([]any); len(args) > 1 {
				fmt.Fprintf(c.Stdout, "    runs:    %s %s\n", peerDisplay(pyval.Str(args[0])), args[1])
			}
			for _, pair := range []struct{ key, label string }{{"unit_path", "file:   "}, {"state", "state:  "}, {"hermes_home", "home:   "}, {"not_applied", "report: "}} {
				value := authString(item, pair.key)
				if value != "" {
					fmt.Fprintf(c.Stdout, "    %s %s\n", pair.label, peerDisplay(value))
				}
			}
			for _, note := range item.M["notes"].([]any) {
				fmt.Fprintln(c.Stdout, "    note:    "+pyval.Str(note))
			}
		}
		if apply && len(rows) > 0 {
			fmt.Fprintln(c.Stderr, "✗ Backend migration requires a compatible gateway webapp runtime. No services were changed.")
		}
	}
	if apply && len(rows) > 0 {
		return 1
	}
	return 0
}

func gatewayBackendStatus(c *Ctx) int {
	path := filepath.Join(home.Dir(), "backend_migration.json")
	status := peerObject("state", "none", "step", "", "steps", []any{}, "message", "", "old_address", "", "new_address", "", "started_at", 0.0, "finished_at", nil, "manual_steps", []any{})
	if fi, err := os.Lstat(path); err == nil {
		var m *pyval.Map
		if fi.Mode().IsRegular() && fi.Size() < 1<<20 {
			m, _ = readJSONFile(path).(*pyval.Map)
		}
		if m == nil {
			status.Set("state", "failed")
			status.Set("message", "Unreadable migration manifest; nothing can be undone automatically")
		} else {
			for _, key := range []string{"state", "step", "message", "old_address", "new_address"} {
				status.Set(key, redact.Force(peerDisplay(authString(m, key))))
			}
			for _, key := range []string{"started_at", "finished_at"} {
				switch m.M[key].(type) {
				case float64, int64:
					status.Set(key, m.M[key])
				}
			}
			var steps []any
			list, _ := m.M["steps"].([]any)
			for _, item := range list {
				if row, ok := item.(*pyval.Map); ok {
					steps = append(steps, peerObject("name", redact.Force(peerDisplay(authString(row, "name"))), "state", redact.Force(peerDisplay(authString(row, "state")))))
				}
			}
			status.Set("steps", steps)
		}
	}
	if boolArg(c, "json") {
		fmt.Fprintln(c.Stdout, pyJSONIndent2(status))
		return 0
	}
	fmt.Fprint(c.Stdout, "Backend migration: "+authString(status, "state"))
	if step := authString(status, "step"); step != "" {
		fmt.Fprintf(c.Stdout, " (step %s)", step)
	}
	fmt.Fprintln(c.Stdout)
	for _, key := range []string{"old_address", "new_address", "message"} {
		if value := authString(status, key); value != "" {
			fmt.Fprintf(c.Stdout, "  %s: %s\n", strings.ReplaceAll(key, "_", " "), value)
		}
	}
	for _, v := range status.M["steps"].([]any) {
		step := v.(*pyval.Map)
		fmt.Fprintf(c.Stdout, "  - %s: %s\n", authString(step, "name"), authString(step, "state"))
	}
	return 0
}
