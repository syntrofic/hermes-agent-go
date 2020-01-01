package plugins

import (
	"fmt"
	"html"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/rich"
)

// UpdateKindLabel is official _UPDATE_KIND display for movable rows.
func UpdateKindLabel(klass string) string {
	switch klass {
	case "catalog":
		return "catalog re-pin"
	case "git":
		return "git pull"
	default:
		return ""
	}
}

// IsUpdateMovableKlass reports whether klass is in official _UPDATE_KIND.
func IsUpdateMovableKlass(klass string) bool {
	return UpdateKindLabel(klass) != ""
}

// UpdateAllPlan mirrors official UpdatePlan without applying updates.
type UpdateAllPlan struct {
	Movable []CheckResult
	Skipped []UpdateAllSkip
	Current int
}

// UpdateAllSkip is one (row, reason) pair from plan_update_all.
type UpdateAllSkip struct {
	Row    CheckResult
	Reason string
}

// PlanUpdateAllSkipNeedsFixing is the needs_trusting skip reason.
func PlanUpdateAllSkipNeedsFixing(needsTrusting string) string {
	return "needs fixing: " + needsTrusting
}

// PlanUpdateAllSkipHeldHermes is the held-for-newer-Hermes skip reason.
func PlanUpdateAllSkipHeldHermes(held string) string {
	return fmt.Sprintf("update available after updating Hermes (%s)", held)
}

// PlanUpdateAllSkipPipDistribution is the non-movable klass skip reason.
func PlanUpdateAllSkipPipDistribution(klass string) string {
	return fmt.Sprintf("%s distribution; Hermes does not upgrade it", klass)
}

// PlanUpdateAllSkipUnknown is the update_available=None fallback reason.
func PlanUpdateAllSkipUnknown(reason string) string {
	if reason != "" {
		return reason
	}
	return "update status unknown"
}

// PlanUpdateAll mirrors official plan_update_all over CheckResult fixtures.
// installs maps plugin name → sidecar row (for held_with_ref). runningVersion
// feeds held_for_newer_hermes. Does not apply updates, pull, or write.
func PlanUpdateAll(results []CheckResult, installs map[string]map[string]any, runningVersion string) UpdateAllPlan {
	plan := UpdateAllPlan{}
	if installs == nil {
		installs = map[string]map[string]any{}
	}
	for _, row := range results {
		switch {
		case row.NeedsTrusting != "":
			plan.Skipped = append(plan.Skipped, UpdateAllSkip{
				Row: row, Reason: PlanUpdateAllSkipNeedsFixing(row.NeedsTrusting),
			})
		case boolPtrTrue(row.UpdateAvailable) && HeldForNewerHermes(row.MinHermes, runningVersion) != "":
			held := HeldForNewerHermes(row.MinHermes, runningVersion)
			plan.Skipped = append(plan.Skipped, UpdateAllSkip{
				Row: row, Reason: PlanUpdateAllSkipHeldHermes(held),
			})
		case boolPtrTrue(row.UpdateAvailable) && HeldWithRef(installs[row.Name]):
			plan.Skipped = append(plan.Skipped, UpdateAllSkip{
				Row: row, Reason: HeldWithRefReason(row.Name),
			})
		case boolPtrTrue(row.UpdateAvailable) && IsUpdateMovableKlass(row.Klass):
			plan.Movable = append(plan.Movable, row)
		case boolPtrTrue(row.UpdateAvailable):
			plan.Skipped = append(plan.Skipped, UpdateAllSkip{
				Row: row, Reason: PlanUpdateAllSkipPipDistribution(row.Klass),
			})
		case row.UpdateAvailable == nil:
			plan.Skipped = append(plan.Skipped, UpdateAllSkip{
				Row: row, Reason: PlanUpdateAllSkipUnknown(row.Reason),
			})
		case row.Reason != "":
			plan.Skipped = append(plan.Skipped, UpdateAllSkip{
				Row: row, Reason: row.Reason,
			})
		default:
			plan.Current++
		}
	}
	return plan
}

func boolPtrTrue(b *bool) bool {
	return b != nil && *b
}

// FormatUpdateAllPlanTable is official _print_plan movable table (Rich HEAVY_HEAD).
func FormatUpdateAllPlanTable(movable []CheckResult) string {
	t := &rich.Table{
		Title: UpdateAllPlanTableTitle,
		Columns: []rich.Column{
			{Header: "#", Style: "dim"},
			{Header: "Plugin", Style: "bold"},
			{Header: "Current"},
			{Header: "Latest"},
			{Header: "Update"},
		},
	}
	for i, row := range movable {
		cur := row.Current
		if cur == "" {
			cur = "-"
		} else if len(cur) > 12 {
			cur = cur[:12]
		}
		latest := row.Latest
		if latest == "" {
			latest = "-"
		} else if len(latest) > 12 {
			latest = latest[:12]
		}
		t.Rows = append(t.Rows, []string{
			fmt.Sprintf("%d", i+1), row.Name, cur, latest, UpdateKindLabel(row.Klass),
		})
	}
	return t.Render(rich.Width())
}

// FormatUpdateAllSkipLine is _print_plan / empty-movable skip typography (non-TTY).
func FormatUpdateAllSkipLine(name, klass, reason string) string {
	return fmt.Sprintf("skipped %s (%s): %s", name, klass, reason)
}

// FormatUpdateAllSkipLineEscaped escapes name/reason like rich.markup.escape.
func FormatUpdateAllSkipLineEscaped(name, klass, reason string) string {
	return fmt.Sprintf("skipped %s (%s): %s", html.EscapeString(name), klass, html.EscapeString(reason))
}

// UpdateAllCheckingLine is cmd_update_all's progress typography.
func UpdateAllCheckingLine() string {
	return "Checking installed plugins for updates..."
}

// UpdateAllNoneToApplyLine is cmd_update_all when movable is empty.
func UpdateAllNoneToApplyLine() string {
	return "✓ No plugin updates to apply."
}

// UpdateAllNoTTYRefuse is cmd_update_all non-interactive refuse without --yes.
func UpdateAllNoTTYRefuse(count int) string {
	return fmt.Sprintf(
		"Not updating: no terminal to confirm. Re-run with --yes to update these %d plugin(s).",
		count)
}

// UpdateAllCancelledLine is cmd_update_all when the user declines the prompt.
func UpdateAllCancelledLine() string {
	return "Cancelled. Nothing was updated."
}

// UpdateAllConfirmPrompt is the TTY confirm prompt typography (no input).
func UpdateAllConfirmPrompt(count int) string {
	return fmt.Sprintf("Update all %d? [Y/n]: ", count)
}

// FormatUpdateAllMovableRow is one table-row shape for _print_plan (plain).
// Current/Latest truncated to 12 chars; Update column is kind label.
func FormatUpdateAllMovableRow(index int, row CheckResult) string {
	cur := row.Current
	if cur == "" {
		cur = "-"
	} else if len(cur) > 12 {
		cur = cur[:12]
	}
	latest := row.Latest
	if latest == "" {
		latest = "-"
	} else if len(latest) > 12 {
		latest = latest[:12]
	}
	return fmt.Sprintf("%d\t%s\t%s\t%s\t%s",
		index, row.Name, cur, latest, UpdateKindLabel(row.Klass))
}

// ShortUpdateFailureDetail is official _short for failure detail (≤200, first line).
func ShortUpdateFailureDetail(reason string) string {
	first := strings.TrimSpace(reason)
	if first == "" {
		return ""
	}
	if i := strings.IndexByte(first, '\n'); i >= 0 {
		first = first[:i]
	}
	first = strings.TrimSpace(first)
	if len(first) <= 200 {
		return first
	}
	return first[:197] + "..."
}

// UpdateAllSummaryMark is the batch summary mark for a status (plain).
func UpdateAllSummaryMark(status string) string {
	switch status {
	case "updated":
		return "✓ updated"
	case "current":
		return "= already current"
	case "failed":
		return "✗ failed"
	default:
		return status
	}
}

// FormatUpdateAllSummaryLine is one cmd_update_all summary line (plain).
func FormatUpdateAllSummaryLine(status, name, detail string) string {
	line := fmt.Sprintf("  %s  %s", UpdateAllSummaryMark(status), name)
	if detail != "" {
		line += "  " + detail
	}
	return line
}

// UpdateAllSectionHeader is the per-plugin section banner (plain).
func UpdateAllSectionHeader(name string) string {
	return "── " + name
}
