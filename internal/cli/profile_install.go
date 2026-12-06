package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/profile"
)

func init() {
	Register("profile install", withStartupHome(cmdProfileInstall))
}

// cmdProfileInstall is hermes_cli.profile_cmd._profile_install.
func cmdProfileInstall(c *Ctx) int {
	source := strArg(c, "source")
	var namePtr *string
	if n := optStr(c, "install_name"); n != nil && strings.TrimSpace(*n) != "" {
		namePtr = n
	}
	force := boolArg(c, "force")
	alias := boolArg(c, "alias")
	yes := boolArg(c, "yes")

	die := func(msg string) int {
		fmt.Fprintf(c.Stdout, "Error: %s\n", msg)
		return 1
	}

	tmp, err := os.MkdirTemp("", "hermes_dist_preview_*")
	if err != nil {
		return die(err.Error())
	}
	defer os.RemoveAll(tmp)

	plan, err := profile.PlanInstall(source, tmp, namePtr)
	if err != nil {
		return die(err.Error())
	}
	renderDistributionPlan(c, plan)
	if !yes && !askYes(c, "\nProceed with install? [y/N] ") {
		fmt.Fprintln(c.Stdout, "Install cancelled.")
		return 0
	}

	plan, err = profile.InstallDistribution(source, namePtr, force, alias)
	if err != nil {
		return die(err.Error())
	}
	fmt.Fprintf(c.Stdout, "\n✓ Installed '%s' v%s\n", plan.Manifest.Name, plan.Manifest.Version)
	fmt.Fprintf(c.Stdout, "  Profile path: %s\n", plan.TargetDir)
	if len(plan.Manifest.EnvRequires) > 0 {
		fmt.Fprintf(c.Stdout,
			"  Next: copy .env.EXAMPLE to .env and fill in required keys:\n    %s\n",
			filepath.Join(plan.TargetDir, profile.EnvExampleFilename))
	}
	if plan.HasCron {
		fmt.Fprintf(c.Stdout,
			"  Cron jobs were included but are NOT scheduled automatically.\n  Review them with:  hermes -p %s cron list\n",
			plan.Manifest.Name)
	}
	fmt.Fprintf(c.Stdout, "\n  Use with:      hermes -p %s chat\n", plan.Manifest.Name)
	return 0
}

func renderDistributionPlan(c *Ctx, plan profile.InstallPlan) {
	mf := plan.Manifest
	fmt.Fprintf(c.Stdout, "\nDistribution: %s v%s\n", mf.Name, mf.Version)
	if mf.Description != "" {
		fmt.Fprintf(c.Stdout, "  %s\n", mf.Description)
	}
	if mf.Author != "" {
		fmt.Fprintf(c.Stdout, "  Author:   %s\n", mf.Author)
	}
	if mf.HermesRequires != "" {
		fmt.Fprintf(c.Stdout, "  Requires: Hermes %s\n", mf.HermesRequires)
	}
	fmt.Fprintf(c.Stdout, "  Source:   %s\n", plan.Provenance)
	fmt.Fprintf(c.Stdout, "  Target:   %s\n", plan.TargetDir)
	if plan.Existing {
		if st, err := os.Stat(filepath.Join(plan.TargetDir, profile.ManifestFilename)); err == nil && st.Mode().IsRegular() {
			fmt.Fprintln(c.Stdout, "  (profile exists — will overwrite distribution-owned files only)")
		} else {
			fmt.Fprintln(c.Stdout,
				"  ⚠ Profile exists but is NOT a distribution.  Installing here will\n"+
					"    overwrite its SOUL.md and mcp.json and replace any skill or cron job\n"+
					"    of the same name the distribution ships.\n"+
					"    Your memories, sessions, auth.json, and .env will be preserved,\n"+
					"    but any hand-edits to distribution-owned files will be lost.")
		}
	}
	if len(mf.EnvRequires) > 0 {
		fmt.Fprintln(c.Stdout, "\n  Env vars:")
		for _, er := range mf.EnvRequires {
			tag := "optional"
			if er.Required {
				tag = "required"
			}
			line := fmt.Sprintf("    %s (%s)", er.Name, tag)
			if er.Description != "" {
				line += " — " + er.Description
			}
			fmt.Fprintln(c.Stdout, line)
		}
	}
	if plan.HasCron {
		fmt.Fprintln(c.Stdout,
			"\n  ⚠ This distribution ships cron jobs.  They will NOT run "+
				"automatically — review and enable manually.")
	}
}
