package cli

import (
	"fmt"

	"github.com/syntrofic/hermes-agent-go/internal/gateway"
)

func init() { Register("gateway migrate-legacy", cmdGatewayMigrateLegacy) }

func cmdGatewayMigrateLegacy(c *Ctx) int {
	var units []*gateway.Supervisor
	for _, system := range []bool{false, true} {
		unit := gatewayManager(system)
		if unit.Platform != "linux" && unit.Platform != "darwin" {
			fmt.Fprintln(c.Stdout, "Legacy unit migration only applies to systemd-based Linux hosts.")
			return 0
		}
		if unit.HasLegacyUnit() {
			units = append(units, unit)
		}
	}
	if len(units) == 0 {
		fmt.Fprintln(c.Stdout, "No legacy Hermes gateway units found.")
		return 0
	}
	fmt.Fprintln(c.Stdout, "\nLegacy Hermes gateway unit(s) found:")
	for _, unit := range units {
		scope := "user"
		if unit.System {
			scope = "system"
		}
		fmt.Fprintf(c.Stdout, "  %s  (%s scope)\n", unit.LegacyPath(), scope)
	}
	fmt.Fprintln(c.Stdout)
	if boolArg(c, "dry_run") {
		fmt.Fprintln(c.Stdout, "(dry-run — nothing removed)")
		return 0
	}
	if !boolArg(c, "yes") {
		if yes, ok := setupConfirm(c, "Remove these legacy units?", true); !ok || !yes {
			fmt.Fprintln(c.Stdout, "Skipped. Run again with: hermes gateway migrate-legacy")
			return 0
		}
	}
	remaining := 0
	for _, unit := range units {
		if err := unit.RemoveLegacyUnit(); err != nil {
			remaining++
			fmt.Fprintf(c.Stdout, "  ⚠ Could not remove %s: %v\n", unit.LegacyPath(), err)
		} else {
			fmt.Fprintf(c.Stdout, "  ✓ Removed %s\n", unit.LegacyPath())
		}
	}
	fmt.Fprintln(c.Stdout)
	if remaining > 0 {
		cliPrintWarning(c.Stdout, fmt.Sprintf("%d legacy unit(s) still present — see messages above.", remaining))
	} else {
		cliPrintSuccess(c.Stdout, fmt.Sprintf("Removed %d legacy unit(s).", len(units)))
	}
	return 0
}
