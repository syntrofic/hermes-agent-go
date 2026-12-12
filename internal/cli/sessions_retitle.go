package cli

import (
	"context"
	"errors"
	"fmt"
	"unicode"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/agent"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func cmdSessionsRetitle(c *Ctx) int {
	db, ok := openSessionsWriter(c)
	if !ok {
		return 1
	}
	defer db.Close()
	fail := func(err error) int { fmt.Fprintln(c.Stdout, "Error:", err); return 1 }
	candidates, err := db.SkillSessions(intArg(c, "limit", 200))
	if err != nil {
		return fail(err)
	}
	if len(candidates) == 0 {
		fmt.Fprintln(c.Stdout, "No sessions were titled from a /skill invocation.")
		return 0
	}
	apply := boolArg(c, "apply")
	mode := ""
	if !apply {
		mode = " (dry run — pass --apply to write)"
	}
	fmt.Fprintf(c.Stdout, "%d session(s) opened with a /skill%s:\n", len(candidates), mode)
	changed := 0
	for _, row := range candidates {
		next := agent.GenerateTitle(context.Background(), store.SkillDescription(row.Content))
		if next == "" || next == row.Title {
			continue
		}
		first, _ := utf8.DecodeRuneInString(next)
		if !unicode.IsLetter(first) && !unicode.IsNumber(first) {
			fmt.Fprintf(c.Stdout, "  %s\n    kept %s — got %s\n", row.ID, pyval.Repr(row.Title), pyval.Repr(next))
			continue
		}
		fmt.Fprintf(c.Stdout, "  %s\n    %s\n    → %s\n", row.ID, pyval.Repr(row.Title), pyval.Repr(next))
		changed++
		if !apply {
			continue
		}
		_, err = db.SetUserTitle(row.ID, next)
		if err == nil {
			continue
		}
		var conflict *store.TitleError
		if !errors.As(err, &conflict) {
			return fail(err)
		}
		deduped, err := db.NextTitleInLineage(next)
		if err != nil {
			return fail(err)
		}
		if _, err = db.SetUserTitle(row.ID, deduped); err != nil {
			if !errors.As(err, &conflict) {
				return fail(err)
			}
			fmt.Fprintf(c.Stdout, "    skipped: %s\n", conflict.Msg)
			changed--
		} else {
			fmt.Fprintf(c.Stdout, "    (renamed to %s — title was taken)\n", pyval.Repr(deduped))
		}
	}
	if changed == 0 {
		fmt.Fprintln(c.Stdout, "  every title already reflects the user's request.")
	} else if apply {
		fmt.Fprintf(c.Stdout, "✓ Re-titled %d session(s).\n", changed)
	}
	return 0
}

func init() { Register("sessions retitle-skills", cmdSessionsRetitle) }
