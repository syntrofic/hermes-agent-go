package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() { Register("gateway migrate", cmdGatewayMigrate) }

type migrationTarget struct {
	gateway.Profile
	services []*gateway.Supervisor
}

func (p migrationTarget) serviceLabel() string {
	if len(p.services) == 0 {
		return "none"
	}
	var labels []string
	for _, s := range p.services {
		labels = append(labels, s.Manager())
	}
	return strings.Join(labels, " + ")
}

type gatewayMigration struct {
	root                                string
	profiles                            []migrationTarget
	excluded, blockers, notices, served []string
	flag, interrupted, converged        bool
}

func gatewayMigrationPlan() *gatewayMigration {
	plan := &gatewayMigration{root: home.DefaultRoot()}
	defaultSnap := gateway.ProbeHome(plan.root)
	if liveDefaultMultiplexer() {
		state, _ := readJSONFile(filepath.Join(plan.root, "gateway_state.json")).(*pyval.Map)
		if state != nil {
			profiles, _ := state.M["served_profiles"].([]any)
			for _, v := range profiles {
				if name, ok := v.(string); ok && home.ProfileIDRe.MatchString(name) {
					plan.served = append(plan.served, name)
				}
			}
		}
	}
	all := gateway.ListProfiles()
	if len(all) == 0 || !all[0].IsDefault {
		all = append([]gateway.Profile{{Name: "default", IsDefault: true, Path: plan.root}}, all...)
	}
	secondaryUnits := false
	claims := map[string]string{}
	for _, profile := range all {
		entry := migrationTarget{Profile: profile}
		cfg, err := config.LoadUser(filepath.Join(profile.Path, "config.yaml"))
		if err != nil {
			plan.blockers = append(plan.blockers, fmt.Sprintf("Profile '%s': could not load its gateway config.", profile.Name))
			cfg = pyval.NewMap()
		}
		if profile.IsDefault {
			plan.flag = strings.EqualFold(setupValue(cfg, "gateway.multiplex_profiles", "false"), "true")
		} else if strings.EqualFold(setupValue(cfg, "gateway.standalone", "false"), "true") {
			plan.excluded = append(plan.excluded, profile.Name)
			continue
		}
		if !profile.IsDefault && defaultSnap.Running && entry.PID == all[0].PID {
			entry.PID = 0
		}
		for _, system := range []bool{false, true} {
			manager := gatewayManager(system)
			if system && manager.Platform != "linux" {
				continue
			}
			manager.ProfileHome = profile.Path
			if st, err := os.Lstat(manager.Path()); err == nil && st.Mode().IsRegular() {
				entry.services = append(entry.services, manager)
			}
		}
		if !profile.IsDefault && (entry.PID > 0 || len(entry.services) > 0) {
			secondaryUnits = true
		}
		plan.profiles = append(plan.profiles, entry)
		// Read each profile independently. The invoking shell must never
		// contribute a token to a different profile's ownership claim.
		env := dotenv.ParseFile(filepath.Join(profile.Path, ".env"))
		for _, platform := range []string{"telegram", "discord", "slack", "whatsapp_cloud", "matrix", "mattermost", "line"} {
			key := sendTokenEnv[platform]
			switch platform {
			case "matrix":
				key = "MATRIX_ACCESS_TOKEN"
			case "mattermost":
				key = "MATTERMOST_TOKEN"
			case "line":
				key = "LINE_CHANNEL_ACCESS_TOKEN"
			}
			if strings.EqualFold(setupValue(cfg, "platforms."+platform+".enabled", "true"), "false") {
				continue
			}
			value := strings.TrimSpace(env[key])
			if value == "" {
				value = setupValue(cfg, "platforms."+platform+".token", "")
			}
			if value == "" || strings.HasPrefix(value, "${") {
				continue
			}
			claim := platform + "\x00" + value
			if prev, ok := claims[claim]; ok {
				plan.blockers = append(plan.blockers, fmt.Sprintf("Profiles '%s' and '%s' both hold the same %s credential (%s): one platform token can serve only one gateway. Give '%s' its own bot token or remove %s from the other profile.", prev, profile.Name, platform, key, profile.Name, key))
			} else {
				claims[claim] = profile.Name
			}
		}
		if !profile.IsDefault {
			for _, platform := range []string{"whatsapp_cloud", "teams", "line", "bluebubbles"} {
				if strings.EqualFold(setupValue(cfg, "platforms."+platform+".enabled", "false"), "true") {
					plan.blockers = append(plan.blockers, fmt.Sprintf("Profile '%s' enables %s, which needs a verified /p/%s/ ingress on the default listener.", profile.Name, platform, profile.Name))
				}
			}
		}
	}
	_, err := os.Stat(filepath.Join(plan.root, "gateway_migration.json"))
	plan.interrupted = err == nil && plan.flag && len(plan.served) == 0
	plan.converged = !plan.interrupted && !secondaryUnits && (plan.flag || len(plan.served) > 1)
	if len(plan.profiles) < 2 {
		plan.notices = append(plan.notices, "Only one profile exists: nothing to multiplex.")
	} else {
		plan.notices = append(plan.notices, "Profiles created after the migration are served by the running multiplexer as soon as they exist (it rescans profiles/ on create/delete and every 30s).")
	}
	return plan
}

func (p *gatewayMigration) print(c *Ctx, dry bool) {
	w := c.Stdout
	if dry {
		fmt.Fprintln(w, "Migration plan (dry run — nothing changed)")
	} else {
		fmt.Fprintln(w, "Migration plan")
	}
	fmt.Fprintf(w, "  default home: %s\n\n  profile      gateway pid   service\n", p.root)
	var actions, signals []string
	var manager string
	for _, entry := range p.profiles {
		pid := "-"
		stop := "supervised by " + entry.serviceLabel()
		var steps []string
		if entry.PID > 0 {
			pid = strconv.Itoa(entry.PID)
			stop = "pid " + pid
			steps = append(steps, "stop pid "+pid)
		}
		fmt.Fprintf(w, "  %-12s %-13s %s\n", entry.Name, pid, entry.serviceLabel())
		for _, s := range entry.services {
			if manager == "" {
				manager, _, _ = strings.Cut(s.Manager(), " ")
			}
			steps = append(steps, "uninstall "+s.Manager())
		}
		if !entry.IsDefault && len(steps) > 0 {
			actions = append(actions, fmt.Sprintf("  - %s: %s", entry.Name, strings.Join(steps, " + ")))
			signals = append(signals, entry.Name+" ("+stop+")")
		}
	}
	if len(p.excluded) > 0 {
		fmt.Fprintf(w, "  Standalone by config (gateway.standalone: true), left alone: %s\n    (temporary compatibility shim; remove the key and re-run once the gaps it covers for you are fixed)\n", strings.Join(p.excluded, ", "))
	}
	fmt.Fprintln(w)
	if p.converged {
		state := "flag on"
		if len(p.served) > 0 {
			state = "serving " + strings.Join(p.served, ", ")
		}
		fmt.Fprintf(w, "  ✓ The default gateway is already multiplexing (%s).\n", state)
		return
	}
	if p.interrupted {
		fmt.Fprintf(w, "  ↻ An earlier migration was interrupted before the default gateway came up (flag on, no live multiplexer; manifest %s).\n", filepath.Join(p.root, "gateway_migration.json"))
	} else if p.flag && len(actions) > 0 {
		fmt.Fprintln(w, "  ↻ Half-migrated host: the flag is on, but the profile(s) below still own a gateway. This run converges them.")
	}
	if len(p.profiles) > 1 {
		if len(actions) == 0 {
			fmt.Fprintln(w, "  No secondary profile runs its own gateway; the only step is turning the flag on:")
		} else {
			fmt.Fprintln(w, "  Steps:")
			fmt.Fprintln(w, strings.Join(actions, "\n"))
		}
		fmt.Fprintf(w, "  - default: set gateway.multiplex_profiles: true in %s\n", filepath.Join(p.root, "config.yaml"))
		mode, where := "start", " (detached)"
		if manager != "" {
			where = " via " + manager
		}
		main := p.profiles[0]
		if main.PID > 0 || len(main.services) > 0 {
			mode = "restart"
			stop := "supervised by " + main.serviceLabel()
			if main.PID > 0 {
				stop = "pid " + strconv.Itoa(main.PID)
			}
			signals = append(signals, "default ("+stop+", restarted onto the new flag)")
		}
		fmt.Fprintf(w, "  - default: %s the gateway%s, verify it serves %d profiles\n", mode, where, len(p.profiles))
		fmt.Fprintf(w, "  - record the previous state in %s (used to undo a FAILED apply, and to resume this command after a crash)\n", filepath.Join(p.root, "gateway_migration.json"))
		if len(signals) > 0 {
			fmt.Fprintf(w, "\n  ⚠ This SIGTERMs running gateway process(es): %s.\n    They drain in-flight turns and exit; their profiles are served by the host gateway afterwards.\n", strings.Join(signals, ", "))
		}
	}
	if len(p.blockers) > 0 {
		fmt.Fprintln(w, "\n  ✗ Blockers (fix these first, nothing will be changed):")
		for _, s := range p.blockers {
			fmt.Fprintln(w, "    • "+s)
		}
	}
	if len(p.notices) > 0 {
		fmt.Fprintln(w, "\n  Notices:")
		for _, s := range p.notices {
			fmt.Fprintln(w, "    • "+s)
		}
	}
}

func cmdGatewayMigrate(c *Ctx) int {
	modes := []string{}
	for _, v := range []string{"apply", "restore", "status"} {
		if boolArg(c, v) {
			modes = append(modes, v)
		}
	}
	applyOpts := strArg(c, "address") != "" || strArg(c, "expect") != "" || boolArg(c, "keep_webapp_address") || boolArg(c, "force_interrupt")
	backendOpts := len(modes) > 0 || applyOpts || boolArg(c, "detach")
	usage := func(s string) int { fmt.Fprintln(c.Stderr, "✗ "+s); return 2 }
	if boolArg(c, "backends") {
		switch {
		case !backendOpts && (boolArg(c, "yes") || boolArg(c, "multiplex")):
			return usage("--backends is a read-only report; it cannot be combined with --yes or --multiplex.")
		case len(modes) > 1:
			return usage("--apply, --restore and --status are mutually exclusive.")
		case boolArg(c, "multiplex"):
			return usage("--backends cannot be combined with --multiplex.")
		case boolArg(c, "dry_run") && len(modes) > 0 && !boolArg(c, "apply"):
			return usage("--dry-run goes with --apply only.")
		case !boolArg(c, "apply") && applyOpts:
			return usage("--address, --keep-webapp-address, --force-interrupt and --expect go with --apply.")
		case boolArg(c, "detach") && !boolArg(c, "apply") && !boolArg(c, "restore"):
			return usage("--detach goes with --apply or --restore.")
		case boolArg(c, "detach") && boolArg(c, "dry_run"):
			return usage("--detach cannot be combined with --dry-run.")
		}
		return cmdGatewayBackends(c)
	}
	if boolArg(c, "json") {
		return usage("--json is only supported with --backends.")
	}
	if backendOpts {
		return usage("--apply/--restore/--status and their options go with --backends.")
	}
	plan := gatewayMigrationPlan()
	dry := boolArg(c, "dry_run")
	plan.print(c, dry)
	if dry || plan.converged {
		return 0
	}
	if len(plan.blockers) > 0 {
		return 1
	}
	if len(plan.profiles) < 2 {
		return 0
	}
	if !boolArg(c, "yes") && interactive(c) {
		if yes, ok := setupConfirm(c, "Apply this migration now?", true); !ok || !yes {
			fmt.Fprintln(c.Stdout, "Aborted; nothing changed.")
			return 0
		}
	}
	// Never remove a profile's only running gateway. This build can retire
	// dormant, owned units after a live host already attests serving them.
	for _, p := range plan.profiles {
		if !slices.Contains(plan.served, p.Name) || !p.IsDefault && p.PID > 0 || plan.interrupted {
			fmt.Fprintln(c.Stderr, "✗ Cannot verify that the host gateway serves every profile. No services or configuration were changed.")
			return 1
		}
		if !p.IsDefault && len(p.services) > 0 {
			fmt.Fprintln(c.Stderr, "✗ Removing secondary services requires the host gateway migration runtime. No services or configuration were changed.")
			return 1
		}
	}
	return 0
}
