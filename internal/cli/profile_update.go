package cli

import (
	"fmt"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/profile"
)

func init() {
	Register("profile update", withStartupHome(cmdProfileUpdate))
}

// cmdProfileUpdate is hermes_cli.profile_cmd._profile_update.
func cmdProfileUpdate(c *Ctx) int {
	name := strArg(c, "profile_name")
	forceConfig := boolArg(c, "force_config")
	yes := boolArg(c, "yes")

	die := func(msg string) int {
		fmt.Fprintf(c.Stdout, "Error: %s\n", msg)
		return 1
	}

	canon, err := home.CanonValid(name)
	if err != nil {
		return die(err.Error())
	}
	dir := profileDir(canon)
	current, err := profile.ReadManifest(dir)
	if err != nil {
		return die(err.Error())
	}
	if current == nil {
		return die(fmt.Sprintf(
			"Profile '%s' is not a distribution (no distribution.yaml). Only profiles installed via `hermes profile install` can be updated.",
			canon))
	}
	if !yes {
		src := current.Source
		if src == "" {
			src = "(no source)"
		}
		fmt.Fprintf(c.Stdout, "\nUpdate '%s' from: %s\n", canon, src)
		fmt.Fprintf(c.Stdout, "  Currently at version %s\n", current.Version)
		if forceConfig {
			fmt.Fprintln(c.Stdout, "  --force-config set: config.yaml WILL be overwritten.")
		} else {
			fmt.Fprintln(c.Stdout, "  config.yaml will be preserved (pass --force-config to overwrite).")
		}
		fmt.Fprintln(c.Stdout, "  User data (memories, sessions, auth, .env) will NOT be touched.")
		if !askYes(c, "\nProceed? [y/N] ") {
			fmt.Fprintln(c.Stdout, "Update cancelled.")
			return 0
		}
	}
	plan, err := profile.UpdateDistribution(canon, forceConfig)
	if err != nil {
		return die(err.Error())
	}
	fmt.Fprintf(c.Stdout, "\n✓ Updated '%s' → v%s\n", plan.Manifest.Name, plan.Manifest.Version)
	if plan.HasCron {
		fmt.Fprintf(c.Stdout, "  Cron files were refreshed.  Review with:  hermes -p %s cron list\n", plan.Manifest.Name)
	}
	return 0
}
