package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// Official hermes_cli/sessions_cmd.py _cmd_prune_or_archive + hermes_cli/session_filters.py.
func init() {
	Register("sessions prune", func(c *Ctx) int { return cmdSessionsPruneOrArchive(c, true) })
	Register("sessions archive", func(c *Ctx) int { return cmdSessionsPruneOrArchive(c, false) })
}

const neverActiveDefaultDays = 30.0

var (
	durationRE = regexp.MustCompile(`^(\d+(?:\.\d+)?)\s*(s|sec|secs|second|seconds|m|min|mins|minute|minutes|h|hr|hrs|hour|hours|d|day|days|w|wk|wks|week|weeks)$`)
	bareNumRE  = regexp.MustCompile(`^\d+(?:\.\d+)?$`)
	unitSecs   = map[byte]float64{'s': 1, 'm': 60, 'h': 3600, 'd': 86400, 'w': 604800}
)

// parseDurationSeconds is session_filters.parse_duration_seconds.
func parseDurationSeconds(v string) (float64, bool) {
	s := strings.ToLower(strings.TrimSpace(v))
	if bareNumRE.MatchString(s) {
		f, _ := strconv.ParseFloat(s, 64)
		return f * 86400, true
	}
	m := durationRE.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	f, _ := strconv.ParseFloat(m[1], 64)
	return f * unitSecs[m[2][0]], true
}

var isoRE = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})(?:[T ](\d{2})(?::?(\d{2})(?::?(\d{2})(?:[.,](\d{1,6})\d*)?)?)?)?\s*(Z|[+-]\d{2}(?::?\d{2}(?::?\d{2})?)?)?$`)

// pyFromISO covers datetime.fromisoformat's common shapes; naive values are local time.
func pyFromISO(s string) (float64, bool) {
	m := isoRE.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	n := func(x string) int { v, _ := strconv.Atoi(x); return v }
	ns := 0
	if m[7] != "" {
		frac := m[7] + strings.Repeat("0", 6-len(m[7]))
		ns = n(frac) * 1000
	}
	loc := time.Local
	if z := m[8]; z != "" {
		off := 0
		if z != "Z" {
			d := strings.ReplaceAll(z[1:], ":", "")
			off = n(d[0:2])*3600 + func() int {
				if len(d) >= 4 {
					return n(d[2:4]) * 60
				}
				return 0
			}()
			if z[0] == '-' {
				off = -off
			}
		}
		loc = time.FixedZone("", off)
	}
	mo, d, h, mi, sec := n(m[2]), n(m[3]), n(m[4]), n(m[5]), n(m[6])
	if mo < 1 || mo > 12 || d < 1 || d > 31 || h > 23 || mi > 59 || sec > 59 {
		return 0, false
	}
	t := time.Date(n(m[1]), time.Month(mo), d, h, mi, sec, ns, loc)
	if t.Day() != d {
		return 0, false
	}
	return float64(t.UnixNano()) / 1e9, true
}

func parsePointInTime(v, flag string) (float64, error) {
	s := strings.TrimSpace(v)
	if d, ok := parseDurationSeconds(s); ok {
		return float64(time.Now().UnixNano())/1e9 - d, nil
	}
	if ts, ok := pyFromISO(s); ok {
		return ts, nil
	}
	return 0, fmt.Errorf("Invalid value for %s: '%s'. Use a duration like '5h', '30m', '2d', '1w', a bare number of days, or an ISO timestamp like '2026-07-05' or '2026-07-05 14:30'.", flag, v)
}

// formatEpoch is session_filters.format_epoch (local time).
func formatEpoch(v any) string {
	ts, ok := store.CoerceEpoch(v)
	if !ok {
		return "-"
	}
	sec, frac := math.Modf(ts)
	return time.Unix(int64(sec), int64(frac*1e9)).Local().Format("2006-01-02 15:04")
}

type pruneArgs struct {
	f     store.PruneFilters
	descs []string
}

func argInt64(c *Ctx, key string) *int64 {
	switch x := c.Args[key].(type) {
	case int64:
		return &x
	case int:
		v := int64(x)
		return &v
	}
	return nil
}

func argFloat(c *Ctx, key string) *float64 {
	switch x := c.Args[key].(type) {
	case float64:
		return &x
	}
	return nil
}

func argStrPtr(c *Ctx, key string) (string, bool) {
	s, ok := c.Args[key].(string)
	return s, ok
}

var sessionFilterArgs = []string{"older_than", "newer_than", "before", "after", "source", "title", "end_reason", "cwd",
	"min_messages", "max_messages", "model", "provider", "user", "chat_id", "chat_type", "branch", "min_tokens",
	"max_tokens", "min_cost", "max_cost", "min_tool_calls", "max_tool_calls"}

func anyFilterArgs(c *Ctx) bool {
	for _, a := range sessionFilterArgs {
		if c.Args[a] != nil {
			return true
		}
	}
	return false
}

// buildPruneFilters is session_filters.build_prune_filters plus describe_filters' parts.
func buildPruneFilters(c *Ctx) (store.PruneFilters, string, bool, error) {
	var f store.PruneFilters
	type bound struct {
		dst        **float64
		attr, flag string
		tmpl       string
	}
	bounds := []bound{
		{&f.LastActiveBefore, "older_than", "--older-than", "last active before %s"},
		{&f.LastActiveAfter, "newer_than", "--newer-than", "last active after %s"},
		{&f.StartedBefore, "before", "--before", "started before %s"},
		{&f.StartedAfter, "after", "--after", "started after %s"},
	}
	var parts []string
	for _, b := range bounds {
		if raw, ok := argStrPtr(c, b.attr); ok {
			ts, err := parsePointInTime(raw, b.flag)
			if err != nil {
				return f, "", false, err
			}
			v := ts
			*b.dst = &v
		}
	}
	windows := []struct {
		lo, hi          *float64
		label, lof, hif string
	}{
		{f.StartedAfter, f.StartedBefore, "start-time", "--after", "--before"},
		{f.LastActiveAfter, f.LastActiveBefore, "activity", "--newer-than", "--older-than"},
	}
	for _, w := range windows {
		if w.hi != nil && w.lo != nil && *w.lo >= *w.hi {
			return f, "", false, fmt.Errorf("Empty %s window: the %s bound (%s) is not earlier than the %s bound (%s).",
				w.label, w.lof, formatEpoch(*w.lo), w.hif, formatEpoch(*w.hi))
		}
	}
	for _, b := range bounds {
		if *b.dst != nil {
			parts = append(parts, fmt.Sprintf(b.tmpl, formatEpoch(**b.dst)))
		}
	}
	f.Source, f.TitleLike, f.EndReason, f.CwdPrefix = strArg(c, "source"), strArg(c, "title"), strArg(c, "end_reason"), strArg(c, "cwd")
	ints := func(dst **int64, attr string) { *dst = argInt64(c, attr) }
	ints(&f.MinMessages, "min_messages")
	ints(&f.MaxMessages, "max_messages")
	f.ModelLike, f.Provider, f.UserID = strArg(c, "model"), strArg(c, "provider"), strArg(c, "user")
	f.ChatID, f.ChatType, f.BranchLike = strArg(c, "chat_id"), strArg(c, "chat_type"), strArg(c, "branch")
	ints(&f.MinTokens, "min_tokens")
	ints(&f.MaxTokens, "max_tokens")
	f.MinCost, f.MaxCost = argFloat(c, "min_cost"), argFloat(c, "max_cost")
	ints(&f.MinToolCalls, "min_tool_calls")
	ints(&f.MaxToolCalls, "max_tool_calls")
	text := func(v, tmpl string) {
		if v != "" {
			parts = append(parts, fmt.Sprintf(tmpl, v))
		}
	}
	num := func(v any, tmpl string) {
		switch x := v.(type) {
		case *int64:
			if x != nil {
				parts = append(parts, fmt.Sprintf(tmpl, strconv.FormatInt(*x, 10)))
			}
		case *float64:
			if x != nil {
				parts = append(parts, fmt.Sprintf(tmpl, pyval.Str(*x)))
			}
		}
	}
	text(f.Source, "source '%s'")
	text(f.TitleLike, "title contains '%s'")
	text(f.EndReason, "end reason '%s'")
	text(f.CwdPrefix, "cwd under '%s'")
	num(f.MinMessages, ">= %s messages")
	num(f.MaxMessages, "<= %s messages")
	text(f.ModelLike, "model contains '%s'")
	text(f.Provider, "provider '%s'")
	text(f.UserID, "user '%s'")
	text(f.ChatID, "chat '%s'")
	text(f.ChatType, "chat type '%s'")
	text(f.BranchLike, "git branch contains '%s'")
	num(f.MinTokens, ">= %s tokens")
	num(f.MaxTokens, "<= %s tokens")
	num(f.MinCost, ">= $%s")
	num(f.MaxCost, "<= $%s")
	num(f.MinToolCalls, ">= %s tool calls")
	num(f.MaxToolCalls, "<= %s tool calls")
	desc := strings.Join(parts, ", ")
	if desc == "" {
		desc = "no filters (all ended sessions)"
	}
	return f, desc, pruneFiltersTruthy(f), nil
}

// pruneFiltersTruthy is `any(v for k, v in filters.items() if k != "older_than_days")`: a zero
// bound or count is falsy in Python, so `--min-messages 0` alone does not unlock archive.
func pruneFiltersTruthy(f store.PruneFilters) bool {
	for _, p := range []*float64{f.LastActiveBefore, f.LastActiveAfter, f.StartedBefore, f.StartedAfter, f.MinCost, f.MaxCost} {
		if p != nil && *p != 0 {
			return true
		}
	}
	for _, p := range []*int64{f.MinMessages, f.MaxMessages, f.MinTokens, f.MaxTokens, f.MinToolCalls, f.MaxToolCalls} {
		if p != nil && *p != 0 {
			return true
		}
	}
	for _, s := range []string{f.Source, f.TitleLike, f.EndReason, f.CwdPrefix, f.ModelLike, f.Provider, f.UserID, f.ChatID, f.ChatType, f.BranchLike} {
		if s != "" {
			return true
		}
	}
	return false
}

func printTruncated(c *Ctx, more int) {
	fmt.Fprintln(c.Stdout, config.Color(fmt.Sprintf("  … %d more", more), config.ColorDim))
}

func confirmOrExitCodeDeclined(c *Ctx, prompt, declined string) int {
	fmt.Fprint(c.Stdout, prompt)
	line, err := bufio.NewReader(c.Stdin).ReadString('\n')
	if err == io.EOF && line == "" {
		fmt.Fprintln(c.Stdout)
		if f, ok := c.Stdin.(*os.File); ok && isTTY(f) {
			fmt.Fprintln(c.Stdout, declined)
			return 0
		}
		fmt.Fprintln(c.Stdout, "No answer on a non-interactive stdin; nothing was changed. Pass --yes to run it unattended.")
		return 1
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	if ans == "y" || ans == "yes" {
		return -1
	}
	fmt.Fprintln(c.Stdout, declined)
	return 0
}

func pluralS(n int64) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func pyG(f float64) string {
	s := strconv.FormatFloat(f, 'g', 6, 64)
	if strings.Contains(s, "e") {
		mant, exp, _ := strings.Cut(s, "e")
		sign := exp[0]
		digits := strings.TrimLeft(exp[1:], "0")
		if len(digits) < 2 {
			digits = strings.Repeat("0", 2-len(digits)) + digits
		}
		return mant + "e" + string(sign) + digits
	}
	return s
}

func cmdSessionsPruneOrArchive(c *Ctx, prune bool) int {
	db, ok := openSessionsWriter(c)
	if !ok {
		return 1
	}
	defer db.Close()
	if prune && boolArg(c, "never_active") {
		return pruneNeverActive(c, db)
	}
	if prune && !anyFilterArgs(c) {
		c.Args["older_than"] = "90"
	}
	f, desc, anyFilter, err := buildPruneFilters(c)
	if err != nil {
		fmt.Fprintf(c.Stdout, "Error: %v\n", err)
		return 1
	}
	if !prune && !anyFilter {
		fmt.Fprintln(c.Stdout, "Refusing to archive every ended session: pass at least one filter (e.g. --newer-than 5h, --source cli, --title codex).")
		return 1
	}
	no := false
	if !(prune && boolArg(c, "include_archived")) {
		f.Archived = &no
	}
	f.IncludePinned = boolArg(c, "include_pinned")
	f.LineageTipsOnly = !prune
	includeOpen := !prune && boolArg(c, "include_open")
	f.IncludeOpen = includeOpen
	if !f.IncludePinned {
		if n, err := db.CountPruneMatches(f, true); err == nil && n > 0 {
			if prune {
				fmt.Fprintf(c.Stdout, "Note: %d pinned session%s also match these filters but will NOT be deleted (pin is a keep flag). Pass --include-pinned to delete them anyway, or unpin first with `hermes sessions unpin <id>`.\n", n, pluralS(n))
			} else {
				fmt.Fprintf(c.Stdout, "Note: %d pinned session%s also match these filters but will NOT be archived (pin is a keep flag). Unpin first with `hermes sessions unpin <id>` to include them.\n", n, pluralS(n))
			}
		}
	}
	cands, err := db.ListPruneCandidates(f, prune)
	if err != nil {
		fmt.Fprintf(c.Stdout, "Error: %v\n", err)
		return 1
	}
	var skippedOpen int64
	if prune || !includeOpen {
		skippedOpen, _ = db.CountOpenPruneMatches(f)
	}
	if skippedOpen > 0 && prune {
		fmt.Fprintf(c.Stdout, "Note: %d open session%s also match these filters but will be skipped because prune only deletes ended sessions. Use `hermes sessions delete <id>` to remove one explicitly.\n", skippedOpen, pluralS(skippedOpen))
	} else if skippedOpen > 0 {
		fmt.Fprintf(c.Stdout, "Note: %d matching session%s still open — skipped because archive defaults to ended sessions. Use --include-open to archive them too.\n", skippedOpen, pluralS(skippedOpen))
	}
	if len(cands) == 0 {
		fmt.Fprintf(c.Stdout, "No sessions match (%s).\n", desc)
		return 0
	}
	la := func(p store.PruneCandidate) any {
		if p.LastActive.Valid {
			return p.LastActive.Float64
		}
		return nil
	}
	span := fmt.Sprintf("oldest activity %s, newest activity %s", formatEpoch(la(cands[0])), formatEpoch(la(cands[len(cands)-1])))
	dry, yes := boolArg(c, "dry_run"), boolArg(c, "yes")
	if dry || !yes {
		shown := cands
		if !dry && len(shown) > 15 {
			shown = cands[:15]
		}
		fmt.Fprintf(c.Stdout, "%d session(s) match (%s; %s):\n", len(cands), desc, span)
		for _, s := range shown {
			model := s.Model
			if model == "" {
				model = "-"
			}
			if i := strings.LastIndex(model, "/"); i >= 0 {
				model = model[i+1:]
			}
			fmt.Fprintf(c.Stdout, "  %s  %s %s %s %4d msgs  %s\n", s.ID, pyLJust(formatEpoch(la(s)), 17), pyLJust(s.Source, 10),
				pyLJust(pyTitleClip(model, 24), 24), s.MessageCount, pyTitleClip(s.Title, 36))
		}
		if len(cands) > len(shown) {
			printTruncated(c, len(cands)-len(shown))
		}
		if dry {
			verb := "archived"
			if prune {
				verb = "deleted"
			}
			fmt.Fprintf(c.Stdout, "Dry run — nothing %s.\n", verb)
			return 0
		}
	}
	verb := "Archive"
	if prune {
		verb = "Delete"
	}
	if !yes {
		if code := confirmOrExitCode(c, fmt.Sprintf("%s these %d session(s) (%s)? [y/N] ", verb, len(cands), span)); code >= 0 {
			return code
		}
	}
	if prune {
		removed, err := db.PruneSessions(f)
		if err != nil {
			fmt.Fprintf(c.Stdout, "Error: %v\n", err)
			return 1
		}
		store.RemoveSessionFiles(filepath.Join(home.Dir(), "sessions"), removed)
		fmt.Fprintf(c.Stdout, "Pruned %d session(s).\n", len(removed))
		return 0
	}
	n, err := db.ArchiveSessions(f)
	if err != nil {
		fmt.Fprintf(c.Stdout, "Error: %v\n", err)
		return 1
	}
	fmt.Fprintf(c.Stdout, "Archived %d session(s). They're hidden from listings but fully recoverable (nothing was deleted).\n", n)
	return 0
}

func pruneNeverActive(c *Ctx, db *store.DB) int {
	days := neverActiveDefaultDays
	if raw, ok := argStrPtr(c, "older_than"); ok {
		secs, ok := parseDurationSeconds(raw)
		if !ok {
			fmt.Fprintf(c.Stdout, "Error: --older-than '%s' is not a duration. Use a bare number of days or a form like '2d' / '1w'.\n", raw)
			return 1
		}
		days = secs / 86400.0
	}
	cands, err := db.NeverActiveKeyedSessions(days)
	if err != nil {
		fmt.Fprintf(c.Stdout, "Error: %v\n", err)
		return 1
	}
	if len(cands) == 0 {
		fmt.Fprintf(c.Stdout, "No never-active keyed sessions older than %s day(s).\n", pyG(days))
		return 0
	}
	dry := boolArg(c, "dry_run")
	shown := cands
	if !dry && len(shown) > 15 {
		shown = cands[:15]
	}
	fmt.Fprintf(c.Stdout, "%d never-active keyed session(s) older than %s day(s) — no messages, tokens, tool calls or title:\n", len(cands), pyG(days))
	dash := func(s string) string {
		if s == "" {
			return "-"
		}
		return s
	}
	for _, s := range shown {
		fmt.Fprintf(c.Stdout, "  %s  %s %s %s\n", s.ID, pyLJust(formatEpoch(s.StartedAt), 17), pyLJust(dash(s.Source), 10), dash(s.SessionKey))
	}
	if len(cands) > len(shown) {
		printTruncated(c, len(cands)-len(shown))
	}
	if dry {
		fmt.Fprintln(c.Stdout, "Dry run — nothing deleted.")
		return 0
	}
	if !boolArg(c, "yes") {
		if code := confirmOrExitCodeDeclined(c, fmt.Sprintf("Delete %d session(s)? [y/N] ", len(cands)), "Aborted."); code >= 0 {
			return code
		}
	}
	out, err := db.PruneNeverActive(days)
	if err != nil {
		var refusal *store.AuthorityRefusal
		if errors.As(err, &refusal) {
			fmt.Fprintf(c.Stdout, "Error: %s\n", refusal.Reason)
			return 1
		}
		fmt.Fprintf(c.Stdout, "Error: %v\n", err)
		return 1
	}
	store.RemoveSessionFiles(filepath.Join(home.Dir(), "sessions"), out.RemovedIDs)
	fmt.Fprintf(c.Stdout, "Deleted %d never-active session(s) and %d stale routing entr(ies).\n", out.Deleted, out.RoutingDeleted)
	if out.Skipped > 0 {
		fmt.Fprintf(c.Stdout, "Skipped %d session(s) with a live turn or compression lock.\n", out.Skipped)
	}
	return 0
}
