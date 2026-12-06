package cli

// Official hermes_cli/curator.py (v0.23.6): `hermes curator <subcommand>`.

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/argparse"
	"github.com/syntrofic/hermes-agent-go/internal/curator"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func withCuratorHome(h Handler) Handler {
	return func(c *Ctx) int {
		_ = home.EnsureSkeleton() // official main() ensure_hermes_home before dispatch
		return h(c)
	}
}

func init() {
	Register("curator", withCuratorHome(cmdCuratorHelp))
	Register("curator status", withCuratorHome(cmdCuratorStatus))
	Register("curator usage", withCuratorHome(cmdCuratorUsage))
	Register("curator pause", withCuratorHome(func(c *Ctx) int { return curatorSetPaused(c, true) }))
	Register("curator resume", withCuratorHome(func(c *Ctx) int { return curatorSetPaused(c, false) }))
	Register("curator pin", withCuratorHome(func(c *Ctx) int { return curatorSetPin(c, true) }))
	Register("curator unpin", withCuratorHome(func(c *Ctx) int { return curatorSetPin(c, false) }))
	Register("curator lock", withCuratorHome(func(c *Ctx) int { return curatorSetLock(c, true) }))
	Register("curator unlock", withCuratorHome(func(c *Ctx) int { return curatorSetLock(c, false) }))
	Register("curator list-unmanaged", withCuratorHome(cmdCuratorListUnmanaged))
	Register("curator adopt", withCuratorHome(cmdCuratorAdopt))
	Register("curator list-archived", withCuratorHome(cmdCuratorListArchived))
	Register("curator restore", withCuratorHome(cmdCuratorRestore))
	Register("curator archive", withCuratorHome(cmdCuratorArchive))
	Register("curator prune", withCuratorHome(cmdCuratorPrune))
	Register("curator ledger", withCuratorHome(cmdCuratorLedger))
	Register("curator purge", withCuratorHome(cmdCuratorPurge))
	Register("curator backup", withCuratorHome(cmdCuratorBackup))
	Register("curator rollback", withCuratorHome(cmdCuratorRollback))
	Register("curator run", withCuratorHome(cmdCuratorRun))
}

// cmdCuratorHelp is `parent.set_defaults(func=lambda a: (parent.print_help(), 0)[1])`.
func cmdCuratorHelp(c *Ctx) int {
	root, err := Root()
	if err != nil {
		fmt.Fprintln(c.Stderr, "hermes: internal error:", err)
		return 1
	}
	var p *argparse.Parser
	for _, a := range root.Actions {
		if a.Kind == "_SubParsersAction" {
			p = a.Subparser("curator")
		}
	}
	if p == nil {
		return 1
	}
	io.WriteString(c.Stdout, p.FormatHelp())
	return 0
}

func pr(c *Ctx, format string, a ...any) { fmt.Fprintf(c.Stdout, format+"\n", a...) }

// curatorConfirm is hermes_cli.curator._confirm.
func curatorConfirm(c *Ctx, prompt, cancel, eofPrefix string) bool {
	io.WriteString(c.Stdout, prompt)
	line, err := bufio.NewReader(c.Stdin).ReadString('\n')
	if err != nil && line == "" {
		io.WriteString(c.Stdout, eofPrefix)
	} else if a := strings.ToLower(strings.TrimSpace(line)); a == "y" || a == "yes" {
		return true
	}
	pr(c, "%s", cancel)
	return false
}

func rowInt(r *pyval.Map, k string) int64 {
	v, ok := r.Get(k)
	if !ok {
		return 0
	}
	switch x := v.(type) {
	case int64:
		return x
	case bool:
		if x {
			return 1
		}
	case float64:
		return int64(x)
	}
	return 0
}

func rowAny(r *pyval.Map, k string) any { v, _ := r.Get(k); return v }

func rowStrOr(r *pyval.Map, k, def string) string {
	v := rowAny(r, k)
	if v == nil || v == "" || v == false {
		return def
	}
	if s, ok := v.(string); ok {
		return s
	}
	return pyval.Str(v)
}

func padR(s string, n int) string {
	if k := len([]rune(s)); k < n {
		return s + strings.Repeat(" ", n-k)
	}
	return s
}

func printSkillRows(c *Ctx, title string, rows []*pyval.Map) {
	pr(c, "\n%s:", title)
	for _, r := range rows {
		pr(c, "  %s  activity=%3d  use=%3d  view=%3d  patches=%3d  last_activity=%s", padR(rowStrOr(r, "name", ""), 40),
			rowInt(r, "activity_count"), rowInt(r, "use_count"), rowInt(r, "view_count"), rowInt(r, "patch_count"),
			curator.FmtTS(rowAny(r, "last_activity_at")))
	}
}

func printUnmanagedSummary(c *Ctx) {
	un := curator.UnmanagedReport()
	if len(un) == 0 {
		return
	}
	legacy := 0
	for _, r := range un {
		if v, _ := rowAny(r, "has_provenance_key").(bool); !v {
			legacy++
		}
	}
	pr(c, "\nunmanaged (no provenance marker): %d total", len(un))
	pr(c, "  pre-dates marker    %d", legacy)
	pr(c, "  foreground-created  %d", len(un)-legacy)
	pr(c, "  never auto-staled or archived — `hermes curator adopt <name>` hands one over")
}

func printCuratorConfig(c *Ctx) {
	st := curator.LoadState()
	line := "DISABLED"
	switch {
	case curator.Truthy(rowAny(st, "paused")):
		line = "PAUSED"
	case curator.IsEnabled():
		line = "ENABLED"
	}
	pr(c, "curator: %s", line)
	pr(c, "  runs:           %s", pyval.Str(rowAny(st, "run_count")))
	pr(c, "  last run:       %s", curator.FmtTS(rowAny(st, "last_run_at")))
	summary := rowStrOr(st, "last_run_summary", "(none)")
	lines := []string{summary}
	if strings.Contains(summary, "\n") {
		lines = curator.Splitlines(summary)
	}
	if len(lines) == 0 {
		lines = []string{""}
	}
	pr(c, "  last summary:   %s", lines[0])
	for _, l := range lines[1:] {
		pr(c, "                  %s", l)
	}
	if rep := rowAny(st, "last_report_path"); curator.Truthy(rep) {
		p := pyval.Str(rep)
		missing := ""
		if _, err := os.Stat(p); err != nil {
			missing = " (missing)"
		}
		pr(c, "  last report:    %s%s", p, missing)
	}
	ih := curator.IntervalHours()
	if ih%24 == 0 && ih >= 24 {
		pr(c, "  interval:       every %dd", ih/24)
	} else {
		pr(c, "  interval:       every %dh", ih)
	}
	pr(c, "  stale after:    %dd unused", curator.StaleAfterDays())
	pr(c, "  archive after:  %dd unused", curator.ArchiveAfterDays())
	if curator.Consolidate() {
		pr(c, "  consolidate:    on")
	} else {
		pr(c, "  consolidate:    off (prune-only; LLM merge pass opt-in)")
	}
}

func cmdCuratorStatus(c *Ctx) int {
	printCuratorConfig(c)
	if locked, _ := curator.LockedSkillNames(false); len(locked) > 0 {
		pr(c, "\nlocked (%d): %s  (the agent cannot change these; `hermes curator unlock <skill>` lifts it)", len(locked), strings.Join(locked, ", "))
	}
	rows := curator.CuratedReport()
	if len(rows) == 0 {
		pr(c, "\nno curator-managed skills")
		printUnmanagedSummary(c)
		return 0
	}
	byState := map[string][]*pyval.Map{}
	var pinned []string
	agent, bundled := 0, 0
	for _, r := range rows {
		s := rowStrOr(r, "state", "active")
		if v, ok := r.Get("state"); ok {
			s = pyval.Str(v)
		}
		byState[s] = append(byState[s], r)
		if curator.Truthy(rowAny(r, "pinned")) {
			pinned = append(pinned, rowStrOr(r, "name", ""))
		}
		prov := "agent"
		if v, ok := r.Get("provenance"); ok {
			prov = pyval.Str(v)
		}
		switch prov {
		case "agent":
			agent++
		case "bundled":
			bundled++
		}
	}
	pr(c, "\ncurator-managed skills: %d total  (agent-created=%d  bundled=%d)", len(rows), agent, bundled)
	for _, s := range []string{"active", "stale", "archived"} {
		pr(c, "  %s %d", padR(s, 10), len(byState[s]))
	}
	if len(pinned) > 0 {
		pr(c, "\npinned (%d): %s", len(pinned), strings.Join(pinned, ", "))
	}
	printUnmanagedSummary(c)
	active := byState["active"]
	if len(active) == 0 {
		return 0
	}
	recKey := func(r *pyval.Map) string {
		if v := rowAny(r, "last_activity_at"); curator.Truthy(v) {
			return pyval.Str(v)
		}
		if v := rowAny(r, "created_at"); curator.Truthy(v) {
			return pyval.Str(v)
		}
		return ""
	}
	recency := append([]*pyval.Map(nil), active...)
	sort.SliceStable(recency, func(i, j int) bool { return recKey(recency[i]) < recKey(recency[j]) })
	printSkillRows(c, "least recently active (top 5)", top5(recency))
	freqLess := func(a, b *pyval.Map) bool {
		ai, bi := rowInt(a, "activity_count"), rowInt(b, "activity_count")
		if ai != bi {
			return ai < bi
		}
		return rowStrOr(a, "last_activity_at", "") < rowStrOr(b, "last_activity_at", "")
	}
	most := append([]*pyval.Map(nil), active...)
	sort.SliceStable(most, func(i, j int) bool { return freqLess(most[j], most[i]) })
	most = top5(most)
	if rowInt(most[0], "activity_count") > 0 {
		printSkillRows(c, "most active (top 5)", most)
	}
	least := append([]*pyval.Map(nil), active...)
	sort.SliceStable(least, func(i, j int) bool { return freqLess(least[i], least[j]) })
	printSkillRows(c, "least active (top 5)", top5(least))
	return 0
}

func top5(rows []*pyval.Map) []*pyval.Map {
	if len(rows) > 5 {
		return rows[:5]
	}
	return rows
}

func cmdCuratorUsage(c *Ctx) int {
	rows := curator.UsageReport()
	if prov := strArg(c, "provenance"); prov != "" {
		var f []*pyval.Map
		for _, r := range rows {
			if rowAny(r, "provenance") == prov {
				f = append(f, r)
			}
		}
		rows = f
	}
	switch strArg(c, "sort") {
	case "name":
		sort.SliceStable(rows, func(i, j int) bool { return rowStrOr(rows[i], "name", "") < rowStrOr(rows[j], "name", "") })
	case "recent":
		sort.SliceStable(rows, func(i, j int) bool {
			return rowStrOr(rows[j], "last_activity_at", "") < rowStrOr(rows[i], "last_activity_at", "")
		})
	default:
		sort.SliceStable(rows, func(i, j int) bool { return rowInt(rows[j], "activity_count") < rowInt(rows[i], "activity_count") })
	}
	if boolArg(c, "json") {
		arr := make([]any, len(rows))
		for i, r := range rows {
			arr[i] = r
		}
		pr(c, "%s", curator.DumpJSON(arr, 2, false, false))
		return 0
	}
	if len(rows) == 0 {
		pr(c, "curator: no skills found")
		return 0
	}
	counts := map[string]int{}
	for _, r := range rows {
		prov := "agent"
		if v, ok := r.Get("provenance"); ok {
			prov = pyval.Str(v)
		}
		counts[prov]++
	}
	pr(c, "skills: %d total  (agent=%d  bundled=%d  hub=%d  external=%d  plugin=%d)\n", len(rows),
		counts["agent"], counts["bundled"], counts["hub"], counts["external"], counts["plugin"])
	pr(c, "  %s  %s  %4s  %4s  %5s  %4s  last_activity", padR("skill", 40), padR("origin", 8), "use", "view", "patch", "act")
	for _, r := range rows {
		name := []rune(rowStrOr(r, "name", ""))
		if len(name) > 40 {
			name = name[:40]
		}
		prov := "agent"
		if v, ok := r.Get("provenance"); ok {
			prov = pyval.Str(v)
		}
		pr(c, "  %s  %s  %4d  %4d  %5d  %4d  %s", padR(string(name), 40), padR(prov, 8), rowInt(r, "use_count"),
			rowInt(r, "view_count"), rowInt(r, "patch_count"), rowInt(r, "activity_count"), curator.FmtTS(rowAny(r, "last_activity_at")))
	}
	return 0
}

func curatorSetPaused(c *Ctx, paused bool) int {
	curator.SetPaused(paused)
	if paused {
		pr(c, "curator: paused")
	} else {
		pr(c, "curator: resumed")
	}
	return 0
}

var curatorPinMessages = map[bool][4]string{
	true: {
		"cannot pin (only agent-created skills participate in curation)",
		"could not pin '{skill}' — the skill is not curation-eligible (protected built-in or external), or skills/.usage.json is damaged or not writable. `hermes curator list-unmanaged` shows which skills the curator tracks.",
		"pinned '{skill}' (recorded; this skill is unmanaged — auto-transitions never consider it. Run `hermes curator adopt {skill}` to put it under curator management)",
		"pinned '{skill}' (will bypass auto-transitions)",
	},
	false: {
		"there's nothing to unpin (curator only tracks agent-created skills)",
		"could not unpin '{skill}' — the skill is not curation-eligible (protected built-in or external), or skills/.usage.json is damaged or not writable.",
		"unpinned '{skill}' (recorded; this skill is unmanaged — it was never under auto-transitions to begin with)",
		"unpinned '{skill}'",
	},
}

func curatorSetPin(c *Ctx, pinned bool) int {
	msgs := curatorPinMessages[pinned]
	skill := strArg(c, "skill")
	sub := func(s string) string { return strings.ReplaceAll(s, "{skill}", skill) }
	if !curator.IsAgentCreated(skill) {
		pr(c, "curator: '%s' is bundled or hub-installed — %s", skill, msgs[0])
		return 1
	}
	if !curator.SetPinned(skill, pinned) {
		pr(c, "curator: %s", sub(msgs[1]))
		return 1
	}
	if !curator.IsCuratorManaged(skill) {
		pr(c, "curator: %s", sub(msgs[2]))
		return 0
	}
	pr(c, "curator: %s", sub(msgs[3]))
	return 0
}

func curatorSetLock(c *Ctx, locked bool) int {
	verb := "unlock"
	if locked {
		verb = "lock"
	}
	skill := strArg(c, "skill")
	dir := curator.FindSkill(skill)
	if dir == "" {
		pr(c, "curator: no skill named '%s' in the active profile — nothing to %s. `hermes skills list` shows the names.", skill, verb)
		return 1
	}
	key := baseName(dir)
	if !curator.SetLocked(key, locked) {
		pr(c, "curator: could not record the %s for '%s': skills/.usage.json is damaged or not writable. Repair it or move it aside.", verb, key)
		return 1
	}
	if locked {
		pr(c, "curator: locked '%s'. The agent can no longer change it: skill_manage, write_file, patch and terminal refuse, in normal turns and the background passes alike, and the curator won't archive it. It stays readable and auto-loadable, and you can still edit it yourself. Unlock with `hermes curator unlock %s`.", key, key)
	} else {
		pr(c, "curator: unlocked '%s'. The agent may edit it again.", key)
	}
	return 0
}

func baseName(p string) string {
	p = strings.TrimRight(p, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func cmdCuratorListUnmanaged(c *Ctx) int {
	rows := curator.UnmanagedReport()
	if len(rows) == 0 {
		pr(c, "curator: no unmanaged skills — every eligible skill is managed")
		return 0
	}
	pr(c, "unmanaged skills (%d):", len(rows))
	sort.SliceStable(rows, func(i, j int) bool { return rowStrOr(rows[i], "name", "") < rowStrOr(rows[j], "name", "") })
	for _, r := range rows {
		why := "no marker"
		if hp, _ := rowAny(r, "has_provenance_key").(bool); hp {
			why = "created_by:" + rowStrOr(r, "created_by", "null")
		}
		pr(c, "  %s activity=%4d  last_activity=%s  (%s)", padR(rowStrOr(r, "name", ""), 44), rowInt(r, "activity_count"),
			padR(curator.FmtTS(rowAny(r, "last_activity_at")), 14), why)
	}
	pr(c, "\nadopt one with `hermes curator adopt <name>`, or all with `hermes curator adopt --all-unmanaged`")
	return 0
}

func listArg(c *Ctx, key string) []string {
	var out []string
	switch x := c.Args[key].(type) {
	case []any:
		for _, v := range x {
			out = append(out, fmt.Sprint(v))
		}
	case []string:
		out = append(out, x...)
	}
	return out
}

func cmdCuratorAdopt(c *Ctx) int {
	names := listArg(c, "skill")
	all := boolArg(c, "all_unmanaged")
	if all {
		if len(names) > 0 {
			pr(c, "curator: pass either skill names or --all-unmanaged, not both")
			return 1
		}
		names = curator.ListUnmanagedSkillNames()
		if len(names) == 0 {
			pr(c, "curator: no unmanaged skills to adopt")
			return 0
		}
	}
	if len(names) == 0 {
		pr(c, "curator: name a skill to adopt, or pass --all-unmanaged")
		return 1
	}
	if boolArg(c, "dry_run") {
		pr(c, "curator: would adopt %d skill(s) (dry run):", len(names))
		for _, n := range names {
			pr(c, "  + %s", n)
		}
		return 0
	}
	if all && !boolArg(c, "yes") {
		pr(c, "curator: adopt %d unmanaged skill(s) into curator management?", len(names))
		pr(c, "  they become eligible for automatic staleness + archival")
		if !curatorConfirm(c, "  proceed? [y/N] ", "curator: aborted", "") {
			return 1
		}
	}
	failed := 0
	for _, n := range names {
		ok, msg := curator.AdoptSkill(n)
		pr(c, "curator: %s", msg)
		if !ok {
			failed++
		}
	}
	if len(names) > 1 {
		pr(c, "curator: adopted %d/%d", len(names)-failed, len(names))
	}
	if failed > 0 {
		return 1
	}
	return 0
}

func curatorAsUser(c *Ctx, fn func(string) (bool, string), skill string) int {
	prev := curator.LedgerActor
	curator.LedgerActor = "user"
	ok, msg := fn(skill)
	curator.LedgerActor = prev
	pr(c, "curator: %s", msg)
	if ok {
		return 0
	}
	return 1
}

func cmdCuratorRestore(c *Ctx) int { return curatorAsUser(c, curator.RestoreSkill, strArg(c, "skill")) }

func cmdCuratorArchive(c *Ctx) int {
	skill := strArg(c, "skill")
	if curator.Truthy(rowAny(curator.GetRecord(skill), "pinned")) {
		pr(c, "curator: '%s' is pinned — unpin first with `hermes curator unpin %s`", skill, skill)
		return 1
	}
	return curatorAsUser(c, curator.ArchiveSkill, skill)
}

func cmdCuratorListArchived(c *Ctx) int {
	names := curator.ListArchivedSkillNames()
	if len(names) == 0 {
		pr(c, "curator: no archived skills")
	} else {
		pr(c, "%s", strings.Join(names, "\n"))
	}
	return 0
}

// idleDays is _idle_days: days since last activity (falling back to created_at).
func idleDays(r *pyval.Map) (int64, bool) {
	ts := rowAny(r, "last_activity_at")
	if !curator.Truthy(ts) {
		ts = rowAny(r, "created_at")
	}
	if !curator.Truthy(ts) {
		return 0, false
	}
	t, ok := curator.ParseISO(pyval.Str(ts))
	if !ok {
		return 0, false
	}
	d := int64(curator.Now().Sub(t) / (24 * time.Hour))
	if curator.Now().Sub(t) < 0 {
		d = 0
	}
	return d, true
}

func cmdCuratorPrune(c *Ctx) int {
	days := curator.ArchiveAfterDays()
	if v, ok := c.Args["days"]; ok && v != nil {
		days = int64(intArg(c, "days", 0))
	}
	if days < 1 {
		fmt.Fprintf(c.Stderr, "curator: --days must be >= 1 (got %d)\n", days)
		return 2
	}
	type cand struct {
		name string
		idle int64
	}
	var cands []cand
	for _, r := range curator.CuratedReport() {
		if curator.Truthy(rowAny(r, "pinned")) || rowAny(r, "state") == curator.StateArchived {
			continue
		}
		if idle, ok := idleDays(r); ok && idle >= days {
			cands = append(cands, cand{rowStrOr(r, "name", ""), idle})
		}
	}
	if len(cands) == 0 {
		pr(c, "curator: nothing to prune (no unpinned skills idle >= %dd)", days)
		return 0
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].idle > cands[j].idle })
	pr(c, "curator: %d skill(s) idle >= %dd:", len(cands), days)
	for _, x := range cands {
		pr(c, "  %s idle %dd", padR(x.name, 40), x.idle)
	}
	if boolArg(c, "dry_run") {
		pr(c, "\n(dry run — no changes made)")
		return 0
	}
	if !boolArg(c, "yes") && !curatorConfirm(c, fmt.Sprintf("\nArchive %d skill(s)? [y/N] ", len(cands)), "curator: aborted", "\n") {
		return 1
	}
	type fail struct{ name, msg string }
	var failures []fail
	for _, x := range cands {
		if ok, msg := curator.ArchiveSkill(x.name); !ok {
			failures = append(failures, fail{x.name, msg})
		}
	}
	pr(c, "\ncurator: archived %d/%d", len(cands)-len(failures), len(cands))
	if len(failures) > 0 {
		pr(c, "failures:")
		for _, f := range failures {
			pr(c, "  %s: %s", f.name, f.msg)
		}
		return 1
	}
	return 0
}

func cmdCuratorBackup(c *Ctx) int {
	if !curator.BackupEnabled() {
		pr(c, "curator: backups are disabled via config (`curator.backup.enabled: false`); re-enable to snapshot")
		return 1
	}
	reason := strArg(c, "reason")
	if reason == "" {
		reason = "manual"
	}
	snap := curator.SnapshotSkills(reason, nil)
	if snap == "" {
		pr(c, "curator: snapshot failed — check logs (backup disabled or IO error)")
		return 1
	}
	pr(c, "curator: snapshot created at ~/.hermes/skills/.curator_backups/%s", baseName(snap))
	return 0
}

func fmtMB(n int64) string { return curator.PyFixed1(float64(n) / (1 << 20)) }

func cmdCuratorLedger(c *Ctx) int {
	if boolArg(c, "compact") {
		entries, before, after := curator.CompactLedger()
		blobs, freed := curator.GCBlobs()
		pr(c, "curator: ledger compacted — %d entries, %s MB → %s MB; %d unreferenced blob(s) removed (%s MB)",
			entries, fmtMB(before), fmtMB(after), blobs, fmtMB(freed))
		return 0
	}
	limit := intArg(c, "limit", 20)
	if limit == 0 {
		limit = 20
	}
	rows := curator.ListEntries(strArg(c, "skill"), limit)
	if len(rows) == 0 {
		pr(c, "curator: ledger is empty (or skills.ledger is disabled).")
		return 0
	}
	pr(c, "%s %s %s %s skill", padR("id", 14), padR("when", 12), padR("actor", 8), padR("action", 12))
	for _, r := range rows {
		ev, _ := rowAny(r, "evidence").(*pyval.Map)
		extra := ""
		if ev != nil {
			if v := rowAny(ev, "absorbed_into"); curator.Truthy(v) {
				extra = fmt.Sprintf("  → absorbed into '%s'", pyval.Str(v))
			} else if v := rowAny(ev, "rollback_target"); curator.Truthy(v) {
				extra = fmt.Sprintf("  → rollback of %s", pyval.Str(v))
			}
		}
		get := func(k string) string {
			if v, ok := r.Get(k); ok {
				return pyval.Str(v)
			}
			return "?"
		}
		pr(c, "%s %s %s %s %s%s", padR(get("id"), 14), padR(curator.FmtTS(rowAny(r, "ts")), 12), padR(get("actor"), 8),
			padR(get("action"), 12), get("skill"), extra)
	}
	pr(c, "\nRoll back a single mutation with `hermes curator rollback <id>`; whole-tree snapshots remain available via `hermes curator rollback --list`.")
	return 0
}

func cmdCuratorPurge(c *Ctx) int {
	ttl := int64(0)
	if v, ok := c.Args["days"]; ok && v != nil {
		ttl = int64(intArg(c, "days", 0))
	} else {
		ttl = curator.ArchiveTTLDays()
	}
	if ttl <= 0 {
		pr(c, "curator: purge disabled (curator.archive_ttl_days is 0). Set the config key or pass --days N to purge archives older than N days.")
		return 1
	}
	cands, ok := curator.PurgeCandidates(ttl)
	if !ok {
		pr(c, "curator: no archive directory — nothing to purge.")
		return 0
	}
	if len(cands) == 0 {
		pr(c, "curator: no archived skills older than %dd.", ttl)
		return 0
	}
	pr(c, "Archived skills older than %dd:", ttl)
	for _, p := range cands {
		pr(c, "  %s", baseName(p))
	}
	if boolArg(c, "dry_run") {
		pr(c, "(dry run — nothing deleted)")
		return 0
	}
	if !boolArg(c, "yes") && !curatorConfirm(c, fmt.Sprintf("Permanently delete %d archived skill(s)? [y/N] ", len(cands)), "cancelled", "\n") {
		return 1
	}
	purged := 0
	for _, p := range cands {
		if err := curator.PurgeArchived(p, ttl); err != nil {
			pr(c, "curator: failed to purge %s: %s", baseName(p), err)
			continue
		}
		purged++
	}
	pr(c, "curator: purged %d archived skill(s). Ledger entries recorded.", purged)
	return 0
}

func reportRollback(c *Ctx, ok bool, msg string) int {
	if ok {
		pr(c, "curator: %s", msg)
		return 0
	}
	pr(c, "curator: rollback failed — %s", msg)
	return 1
}

func cmdCuratorRollback(c *Ctx) int {
	if id := strArg(c, "entry_id"); id != "" {
		entry := curator.GetEntry(id)
		if entry == nil {
			pr(c, "curator: no ledger entry '%s'. See `hermes curator ledger` for entry ids, or use `--id <snapshot>` for whole-tree snapshot rollback.", id)
			return 1
		}
		get := func(k string) string {
			if v, ok := entry.Get(k); ok {
				return pyval.Str(v)
			}
			return "?"
		}
		pr(c, "Rollback target: ledger entry %s", id)
		pr(c, "  action: %s", get("action"))
		pr(c, "  skill:  %s", get("skill"))
		pr(c, "  actor:  %s", get("actor"))
		pr(c, "  when:   %s", get("ts"))
		pr(c, "  files:  %d", curator.EntryTouchedCount(entry))
		if !boolArg(c, "yes") && !curatorConfirm(c, "Restore this mutation's before-state? [y/N] ", "cancelled", "\n") {
			return 1
		}
		ok, msg := curator.RollbackEntry(id)
		return reportRollback(c, ok, msg)
	}
	if boolArg(c, "list") {
		pr(c, "%s", curator.SummarizeBackups())
		return 0
	}
	backupID := strArg(c, "backup_id")
	target := curator.ResolveBackup(backupID)
	if target == "" {
		if len(curator.ListBackups()) == 0 {
			pr(c, "curator: no snapshots exist yet. Take one with `hermes curator backup` or wait for the next curator run.")
		} else {
			q := "your query"
			if backupID != "" {
				q = "id " + pyval.Repr(backupID)
			}
			pr(c, "curator: no snapshot matching %s.", q)
			pr(c, "Available:")
			pr(c, "%s", curator.SummarizeBackups())
		}
		return 1
	}
	man := curator.ReadManifest(target)
	pr(c, "Rollback target: %s", baseName(target))
	if len(man.Keys) > 0 {
		g := func(k string) string {
			if v, ok := man.Get(k); ok {
				return pyval.Str(v)
			}
			return "?"
		}
		pr(c, "  reason:      %s", g("reason"))
		pr(c, "  created_at:  %s", g("created_at"))
		pr(c, "  skill files: %s", g("skill_files"))
		cron, isMap := rowAny(man, "cron_jobs").(*pyval.Map)
		if !curator.Truthy(rowAny(man, "cron_jobs")) {
			cron, isMap = pyval.NewMap(), true
		}
		if isMap {
			if curator.Truthy(rowAny(cron, "backed_up")) {
				jc := "0"
				if v, ok := cron.Get("jobs_count"); ok {
					jc = pyval.Str(v)
				}
				pr(c, "  cron jobs:   %s (will be restored for skill-link fields only)", jc)
			} else {
				reason := "not captured"
				if v, ok := cron.Get("reason"); ok {
					reason = pyval.Str(v)
				}
				pr(c, "  cron jobs:   not in snapshot (%s)", reason)
			}
		}
	}
	pr(c, "\nThis will replace the current ~/.hermes/skills/ tree (a safety snapshot of the current state is taken first so this is undoable). Cron jobs that still exist will have their skills/skill fields restored from the snapshot; all other cron fields are left alone.")
	if !boolArg(c, "yes") && !curatorConfirm(c, "Proceed? [y/N] ", "cancelled", "\n") {
		return 1
	}
	ok, msg, _ := curator.Rollback(baseName(target))
	return reportRollback(c, ok, msg)
}

func cmdCuratorRun(c *Ctx) int {
	if !curator.IsEnabled() {
		pr(c, "curator: disabled via config; enable with `curator.enabled: true`")
		return 1
	}
	dry := boolArg(c, "dry_run")
	background := boolArg(c, "background")
	synchronous := boolArg(c, "synchronous") || !background
	var consolidate *bool
	if boolArg(c, "consolidate") {
		t := true
		consolidate = &t
	}
	if dry {
		pr(c, "curator: running DRY-RUN (report only, no mutations)...")
	} else {
		pr(c, "curator: running review pass...")
	}
	if consolidate == nil && !curator.Consolidate() {
		pr(c, "curator: consolidation is off — running prune-only (deterministic stale/archive). Pass --consolidate or set `curator.consolidate: true` to enable the LLM merge pass.")
	}
	onSummary := func(s string) { pr(c, "%s", s) }
	result := curator.RunCuratorReview(onSummary, dry, consolidate, synchronous)
	auto, _ := rowAny(result, "auto_transitions").(*pyval.Map)
	if auto != nil && len(auto.Keys) > 0 {
		if dry {
			pr(c, "auto (preview): %d candidate skill(s) — no transitions applied in dry-run", rowInt(auto, "checked"))
		} else {
			pr(c, "auto: checked=%d stale=%d archived=%d reactivated=%d", rowInt(auto, "checked"), rowInt(auto, "marked_stale"),
				rowInt(auto, "archived"), rowInt(auto, "reactivated"))
		}
	}
	if !synchronous {
		pr(c, "llm pass running in background — check `hermes curator status` later")
	}
	if dry {
		if synchronous {
			pr(c, "dry-run: no changes applied. Read the report with `hermes curator status` and run `hermes curator run` (no flag) to apply.")
		} else {
			pr(c, "dry-run: no changes applied. When the report lands, read it with `hermes curator status` and run `hermes curator run` (no flag) to apply.")
		}
	}
	return 0
}
