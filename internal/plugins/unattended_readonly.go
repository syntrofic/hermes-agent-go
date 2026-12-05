package plugins

import (
	"fmt"
	"strconv"
)

// HeldWithRefReason is official HELD_WITH_REF typography.
func HeldWithRefReason(name string) string {
	return fmt.Sprintf("held with --ref (installed off the catalog pin); `hermes plugins update %s` moves it", name)
}

// HeldWithRef is official held_with_ref: pinned catalog install with empty catalog.pin.
func HeldWithRef(record map[string]any) bool {
	if record == nil {
		return false
	}
	pinned, _ := record["pinned"].(bool)
	if !pinned {
		return false
	}
	raw, exists := record["catalog"]
	if !exists || !isMap(raw) {
		return false
	}
	block := asStringKeyedMap(raw)
	pin := block["pin"]
	// Python: not block.get("pin") — nil/False/"" are held.
	switch v := pin.(type) {
	case nil:
		return true
	case bool:
		return !v
	case string:
		return v == ""
	default:
		return false
	}
}

// UnattendedResult is one update_all_unattended result row for summary_lines.
type UnattendedResult struct {
	Status string
	Name   string
	Detail string
}

// UnattendedSkipped is one skipped row for summary_lines.
type UnattendedSkipped struct {
	Name   string
	Reason string
}

// UnattendedOutcome is the fixture shape for summary_lines.
type UnattendedOutcome struct {
	Results []UnattendedResult
	Skipped []UnattendedSkipped
}

var unattendedStatusMarks = map[string]string{
	"updated":      "✓ updated",
	"current":      "= already current",
	"failed":       "✗ failed",
	"needs_review": "! needs review",
}

// UnattendedSummaryLines is official summary_lines (plain text).
func UnattendedSummaryLines(outcome UnattendedOutcome) []string {
	var lines []string
	for _, r := range outcome.Results {
		mark := unattendedStatusMarks[r.Status]
		line := fmt.Sprintf("  %s  %s", mark, r.Name)
		if r.Detail != "" {
			line += fmt.Sprintf("  (%s)", r.Detail)
		}
		lines = append(lines, line)
	}
	for _, s := range outcome.Skipped {
		lines = append(lines, fmt.Sprintf("  - skipped %s: %s", s.Name, s.Reason))
	}
	if len(outcome.Results) == 0 {
		lines = append(lines, "  No plugin updates to apply.")
	}
	for _, r := range outcome.Results {
		if r.Status == "needs_review" {
			lines = append(lines, "  Review those with `hermes plugins update <name>` in a terminal.")
			break
		}
	}
	for _, r := range outcome.Results {
		if r.Status == "updated" {
			lines = append(lines, "  Updated plugins were reloaded: MCP servers and skills are live now, Python tools load in new sessions.")
			break
		}
	}
	return lines
}

// PluginsSlashUpdateUsage is official /plugins update misuse typography.
func PluginsSlashUpdateUsage() string {
	return "Usage: /plugins update (updates every plugin that has an update; " +
		"update one with `hermes plugins update <name>` in a terminal)"
}

// PluginsSlashAutoUpdateUsage is official /plugins auto-update bad-arg typography.
func PluginsSlashAutoUpdateUsage() string {
	return "Usage: /plugins auto-update [on|off]"
}

// PluginsSlashAutoUpdateStateLine is the on/off status line (no config write).
func PluginsSlashAutoUpdateStateLine(autoApply bool, checkHours float64) string {
	word := "off"
	if autoApply {
		word = "on"
	}
	// official uses :g on hours
	return fmt.Sprintf("Plugin auto-update: %s (gateway check every %sh; updates load in new sessions)",
		word, strconv.FormatFloat(checkHours, 'g', -1, 64))
}
