package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/estop"
	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/selfupdate"
	"github.com/syntrofic/hermes-agent-go/internal/server"
	"github.com/syntrofic/hermes-agent-go/internal/version"
)

func init() { Register("update", cmdUpdate) }
func cmdUpdate(c *Ctx) int {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(c.Stderr, err)
		return 1
	}
	return updateInstall(c, selfupdate.Detect(exe))
}

type runningService struct {
	kind, profile, manager string
	pid                    int
}

func updateInventory() ([]string, []runningService) {
	profiles := gateway.ListProfiles()
	if len(profiles) == 0 {
		profiles = []gateway.Profile{{Name: "default", Path: home.Dir()}}
	}
	names := []string{}
	var services []runningService
	for _, p := range profiles {
		names = append(names, p.Name)
		snap := gateway.ProbeHome(p.Path)
		for _, pid := range snap.PIDs {
			if snap.Running {
				services = append(services, runningService{"gateway", p.Name, snap.Manager, pid})
			}
		}
		if data, err := os.ReadFile(filepath.Join(p.Path, server.RecordFileName)); err == nil {
			var r server.Record
			if json.Unmarshal(data, &r) == nil && r.PID > 0 && syscall.Kill(r.PID, 0) == nil && (r.Mode == "dashboard" || r.Mode == "serve") {
				services = append(services, runningService{r.Mode, p.Name, "manual process", r.PID})
			}
		}
	}
	return names, services
}
func showUpdatePlan(c *Ctx, inst selfupdate.Install, names []string, services []runningService) {
	w := c.Stdout
	fmt.Fprintf(w, "Update plan:\n  Install: %s (v%s @ %.8s)\n", inst.Kind(), version.Version, version.UpstreamCommit)
	if !inst.Git {
		fmt.Fprintln(w, "  ⚠ This install is NOT updatable in place.\n    Update via: replace the application or installed binary")
	}
	fmt.Fprintln(w, "  Profiles: "+strings.Join(names, ", "))
	if len(services) == 0 {
		fmt.Fprintln(w, "  Running Hermes services: none detected — code swap only.")
		return
	}
	fmt.Fprintf(w, "  Running services to restart (%d):\n", len(services))
	for _, s := range services {
		fmt.Fprintf(w, "    • %s [%s] pid %d — %s\n      restart: manual restart after update\n", s.kind, s.profile, s.pid, s.manager)
	}
}
func updateInstall(c *Ctx, inst selfupdate.Install) int {
	out := c.Stdout
	fail := func(err error, code int) int { fmt.Fprintln(out, err); return code }
	if boolArg(c, "install_id") {
		fmt.Fprintln(out, inst.ID())
		return 0
	}
	if ch := strArg(c, "set_channel"); ch != "" {
		if err := inst.SetChannel(home.ConfigPath(), ch); err != nil {
			return fail(err, 2)
		}
		fmt.Fprintf(out, "Update channel for %s: %s\n", inst.ID(), ch)
		switch ch {
		case "canary":
			fmt.Fprintln(out, "Canary builds can write forward-incompatible state. Back up your data before switching.")
		case "stable":
			fmt.Fprintln(out, "Switching to an older stable release may not read state written by canary. Back up your data first.")
		}
		return 0
	}
	if boolArg(c, "list_venv_holders") {
		fmt.Fprintln(out, "[]")
		return 0
	}
	names, services := updateInventory()
	if boolArg(c, "plan") {
		showUpdatePlan(c, inst, names, services)
		return 0
	}
	if !inst.Git && !boolArg(c, "check") {
		fmt.Fprintln(out, "This installation is not a Hermes Go source checkout. Update the installed application or binary through its distributor.")
		return 2
	}
	channel := strArg(c, "channel")
	if channel == "" {
		var err error
		channel, err = inst.Channel(home.ConfigPath())
		if err != nil {
			return fail(err, 2)
		}
	}
	branch := strArg(c, "branch")
	if !selfupdate.ValidChannel(channel) {
		return fail(errors.New("Invalid channel name"), 2)
	}
	if branch != "" && strArg(c, "channel") != "" {
		return fail(errors.New("Use only one of --branch and --channel."), 2)
	}
	if !boolArg(c, "check") && estop.Engaged(home.Dir()) && !boolArg(c, "force") {
		return fail(errors.New("Hermes is paused. Resume before updating or use --force to keep the pause in effect."), 2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	candidate, err := inst.Check(ctx, branch, channel)
	if err != nil {
		return fail(err, 1)
	}
	if candidate.Before == candidate.After && !boolArg(c, "switch_branch") {
		fmt.Fprintln(out, "✓ Hermes Agent is up to date.")
		return 0
	}
	fmt.Fprintf(out, "Update available: %.12s → %.12s (%s)\n", candidate.Before, candidate.After, candidate.Ref)
	if boolArg(c, "check") {
		return 0
	}
	if len(services) > 0 && !boolArg(c, "no_gateway_restart") {
		showUpdatePlan(c, inst, names, services)
		return fail(errors.New("Running services require a coordinated restart. Stop them or use --no-gateway-restart to restart separately."), 2)
	}
	opts := selfupdate.Options{Switch: boolArg(c, "switch_branch"), KeepStash: boolArg(c, "keep_stash"), NoBackup: boolArg(c, "no_backup")}
	opts.Snapshot = func() error {
		b := backupOptions(c)
		b.Label = "pre-update"
		if b.Quick() != 0 {
			return errors.New("pre-update snapshot failed")
		}
		full := boolArg(c, "backup")
		if cfg, err := config.Load(home.ConfigPath()); err == nil && cfg != nil {
			v, _ := config.GetNested(cfg, []string{"updates", "pre_update_backup"})
			full = full || v == true
		}
		if full {
			b.Home = home.DefaultRoot()
			b.Keep = 3
			if b.Full() != 0 {
				return errors.New("pre-update archive failed")
			}
		}
		return nil
	}
	if err := inst.Apply(ctx, candidate, opts); err != nil {
		return fail(err, 1)
	}
	fmt.Fprintf(out, "✓ Hermes Agent updated to %.12s.\n", candidate.After)
	if len(services) > 0 {
		fmt.Fprintln(out, "Restart the listed services to run the new binary.")
	}
	return 0
}
