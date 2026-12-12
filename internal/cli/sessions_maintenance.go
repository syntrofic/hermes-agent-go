package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func init() {
	Register("sessions clean-markers", withSessionWriter(cleanSessionMarkers))
	Register("sessions repair-routing", withSessionWriter(repairSessionRouting))
	Register("sessions repair-prompts", withSessionWriter(repairSessionPrompts))
	Register("sessions refresh-prompts", withSessionWriter(refreshSessionPrompts))
}

func withSessionWriter(fn func(*Ctx, *store.DB) (int, error)) func(*Ctx) int {
	return func(c *Ctx) int {
		db, ok := openSessionsWriter(c)
		if !ok {
			return 1
		}
		defer db.Close()
		code, err := fn(c, db)
		if err != nil {
			fmt.Fprintf(c.Stdout, "Error: %v\n", err)
			return 1
		}
		return code
	}
}

func cleanSessionMarkers(c *Ctx, db *store.DB) (int, error) {
	dry := boolArg(c, "dry_run")
	action := "Scanning"
	if dry {
		action = "Dry run — scanning"
	}
	fmt.Fprintf(c.Stdout, "%s for stale tool-call marker rows (#78148)…\n", action)
	report, err := db.CleanMarkers(dry, !boolArg(c, "no_backup"))
	if err != nil {
		return 1, err
	}
	switch {
	case len(report.IDs) == 0:
		fmt.Fprintln(c.Stdout, "✓ No affected rows found — nothing to clean.")
	case dry:
		ids := make([]string, len(report.IDs))
		for i, id := range report.IDs {
			ids[i] = strconv.FormatInt(id, 10)
		}
		fmt.Fprintf(c.Stdout, "Would clear %d row(s): ids [%s]\n", len(ids), strings.Join(ids, ", "))
	default:
		if report.Backup != "" {
			fmt.Fprintln(c.Stdout, "  backup:", report.Backup)
		}
		fmt.Fprintf(c.Stdout, "✓ Cleared %d row(s).\n", len(report.IDs))
	}
	return 0, nil
}

func repairSessionRouting(c *Ctx, db *store.DB) (int, error) {
	records, err := db.RoutingOrphans(floatArg(c, "max_gap_seconds", 900))
	if err != nil {
		return 1, err
	}
	adoptable := 0
	for _, r := range records {
		fmt.Fprintf(c.Stdout, "%s  (%s, %d messages)\n", r.ID, r.Source, r.Messages)
		if r.Adoptable() {
			adoptable++
			fmt.Fprintf(c.Stdout, "  → adopt into %s (from %s, evidence: %s)\n", r.Key, r.Donor, r.Evidence)
		} else {
			fmt.Fprintln(c.Stdout, "  ✗ not repairable —", r.Reason)
		}
	}
	switch {
	case len(records) == 0:
		fmt.Fprintln(c.Stdout, "✓ No gateway sessions are missing their routing identity.")
	case adoptable == 0:
		fmt.Fprintf(c.Stdout, "\n%d orphaned session(s) found, none unambiguously repairable. Nothing to do.\n", len(records))
	case !boolArg(c, "apply"):
		fmt.Fprintf(c.Stdout, "\n%d of %d orphaned session(s) can be repaired. Re-run with --apply to perform them.\n", adoptable, len(records))
	default:
		fmt.Fprintln(c.Stdout, "\nStop the gateway before applying — a running gateway still holds the old routing mapping in memory.")
		if code := confirmSessionAction(c, fmt.Sprintf("Adopt %d orphaned session(s)? [y/N] ", adoptable), "Aborted — nothing was changed.", ""); code >= 0 {
			return code, nil
		}
		repaired := 0
		for _, r := range records {
			if !r.Adoptable() {
				continue
			}
			changed, err := db.AdoptRouting(r)
			if err != nil {
				return 1, err
			}
			if changed {
				repaired++
				fmt.Fprintf(c.Stdout, "✓ %s now owns %s\n", r.ID, r.Key)
			} else {
				fmt.Fprintf(c.Stdout, "✗ %s was not adopted (the row changed since it was reported)\n", r.ID)
			}
		}
		fmt.Fprintf(c.Stdout, "\nRepaired %d of %d session(s).\n", repaired, adoptable)
	}
	return 0, nil
}

func resolvePromptTarget(c *Ctx, db *store.DB, ref string) (string, bool, error) {
	if ref == "" {
		return "", true, nil
	}
	id, ok, err := db.ResolveID(ref)
	if err == nil && !ok {
		fmt.Fprintf(c.Stdout, "No session matches %s.\n", pyval.Repr(ref))
	}
	return id, ok, err
}

func sessionReportJSON(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
	return asciiEscape(b.String())
}

func repairSessionPrompts(c *Ctx, db *store.DB) (int, error) {
	id, ok, err := resolvePromptTarget(c, db, strArg(c, "session_id"))
	if err != nil || !ok {
		return 1, err
	}
	findings, skipped, err := db.PromptRepairs(id)
	if err != nil {
		return 1, err
	}
	apply, asJSON := boolArg(c, "apply"), boolArg(c, "json")
	cleared := []string{}
	if !asJSON {
		if len(findings) == 0 {
			if id != "" {
				fmt.Fprintf(c.Stdout, "%s already has no stored prompt; nothing to clear.\n", id)
			} else {
				fmt.Fprintln(c.Stdout, "No degraded stored system prompts found.")
				if len(skipped) > 0 {
					fmt.Fprintf(c.Stdout, "%d row(s) lacked enough tools[] evidence and were left unchanged.\n", len(skipped))
				}
			}
			return 0, nil
		}
		for _, entry := range findings {
			fmt.Fprintf(c.Stdout, "  %s  (%d chars) - %s\n", entry.ID, entry.Chars, entry.Reason)
		}
		if len(skipped) > 0 {
			fmt.Fprintf(c.Stdout, "\nSkipped %d unverifiable row(s) without enough tools[] evidence.\n", len(skipped))
		}
		if !apply {
			fmt.Fprintf(c.Stdout, "\n%d stored prompt(s) can be repaired. Re-run with --apply to clear them; the next turn rebuilds a healthy prompt (one prefix-cache break per session).\n", len(findings))
			return 0, nil
		}
		if code := confirmSessionAction(c, fmt.Sprintf("Clear %d stored prompt(s)? [y/N] ", len(findings)), "Aborted - nothing was changed.", "--json"); code >= 0 {
			return code, nil
		}
	}
	if apply {
		if err = db.ClearPrompts(findings); err != nil {
			return 1, err
		}
		for _, entry := range findings {
			cleared = append(cleared, entry.ID)
		}
	}
	if asJSON {
		// The targeted override inserts "reason" before "prompt_chars" in the JSON object.
		var entries any = findings
		if id != "" && len(findings) > 0 {
			entries = []struct {
				ID     string `json:"id"`
				Reason string `json:"reason"`
				Chars  int    `json:"prompt_chars"`
			}{{id, findings[0].Reason, findings[0].Chars}}
		}
		fmt.Fprint(c.Stdout, sessionReportJSON(struct {
			Findings     any                   `json:"findings"`
			Unverifiable []store.PromptFinding `json:"unverifiable"`
			Apply        bool                  `json:"apply"`
			Cleared      []string              `json:"cleared"`
		}{entries, skipped, apply, cleared}))
	} else {
		fmt.Fprintf(c.Stdout, "\nCleared %d stored prompt(s); the next turn for each rebuilds and persists a healthy prompt.\n", len(cleared))
		fmt.Fprintln(c.Stdout, "One 'Stored system prompt ... is null' warning per repaired session is expected on that rebuild.")
	}
	return 0, nil
}

func refreshSessionPrompts(c *Ctx, db *store.DB) (int, error) {
	id, ok, err := resolvePromptTarget(c, db, strArg(c, "session"))
	if err != nil || !ok {
		return 1, err
	}
	target, count, epoch, err := db.RequestPromptRefresh(id)
	if err != nil {
		return 1, err
	}
	if boolArg(c, "json") {
		session := "null"
		if target != "" {
			session = jsonDumpsASCII(target)
		}
		fmt.Fprintf(c.Stdout, "{\"epoch\": %d, \"session_id\": %s, \"sessions\": %d}\n", epoch, session, count)
	} else {
		if target == "" {
			target = "every session in this profile"
		}
		fmt.Fprintf(c.Stdout, "Requested a system prompt refresh for %s (%d session(s) with a stored prompt).\n", target, count)
		fmt.Fprintln(c.Stdout, "Each rebuilds its prompt from the current SOUL.md, skills and context files on its next turn (one prompt-cache miss per session); conversation history is kept.")
	}
	return 0, nil
}
