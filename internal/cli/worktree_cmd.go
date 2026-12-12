package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/worktree"
)

func init() {
	for _, name := range []string{"worktree", "worktree list", "worktree ls", "worktree audit", "worktree restore", "worktree prune"} {
		Register(name, cmdWorktree)
	}
}
func cmdWorktree(c *Ctx) int {
	r := worktree.New(strArg(c, "repo"), home.Dir())
	if r.Root == "" {
		fmt.Fprintln(c.Stdout, "Not inside a git repository (or pass --repo <path>).")
		return 1
	}
	var older *float64
	if v := c.Args["older_than"]; v != nil {
		n := floatArg(c, "older_than", 0)
		if n < 0 {
			fmt.Fprintln(c.Stdout, "--older-than must be a non-negative number of days.")
			return 1
		}
		older = &n
	}
	switch action := strArg(c, "worktree_action"); action {
	case "", "list", "audit", "ls":
		audit := r.List(older)
		if boolArg(c, "json") {
			printWTJSON(c.Stdout, audit)
		} else {
			printWTAudit(c.Stdout, audit)
		}
	case "prune":
		opt := worktree.Options{Older: older, DryRun: boolArg(c, "dry_run"), TreesOnly: boolArg(c, "trees_only"), BranchesOnly: boolArg(c, "branches_only")}
		result := r.Prune(opt)
		if boolArg(c, "json") {
			printWTJSON(c.Stdout, result)
		} else {
			printWTPrune(c.Stdout, result, opt)
		}
	case "restore":
		name := strArg(c, "name")
		if name == "" {
			fmt.Fprintln(c.Stdout, "Usage: hermes worktree restore <name> [--path DIR]")
			return 1
		}
		result, err := r.Restore(name, strArg(c, "path"))
		if err != nil {
			fmt.Fprintln(c.Stdout, "✗", err)
			return 1
		}
		fmt.Fprintf(c.Stdout, "✓ Restored %s → %s\n", result.Ref, result.Path)
		if result.Detached {
			branch := result.Branch
			if branch == "" {
				branch = "-"
			}
			fmt.Fprintf(c.Stdout, "  Detached at %.12s (branch %s moved or is checked out elsewhere); create a branch with `git switch -c <name>`.\n", result.Head, branch)
		} else {
			fmt.Fprintln(c.Stdout, "  Branch:", result.Branch)
		}
		for _, item := range result.Skipped {
			fmt.Fprintf(c.Stdout, "  Not captured (over the size cap): %s (%d MB)\n", item.Path, item.Bytes/1048576)
		}
	default:
		fmt.Fprintln(c.Stdout, "Unknown worktree action:", action)
		return 1
	}
	return 0
}
func printWTJSON(w io.Writer, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		return
	}
	value, err := pyval.FromJSON(raw)
	if err != nil {
		return
	}
	// The wire protocol retains the decimal point of Python floats.
	root := value.(*pyval.Map)
	for _, section := range []string{"trees", "preserved", "archives", "sweep"} {
		rows, _ := root.M[section].([]any)
		for _, item := range rows {
			row := item.(*pyval.Map)
			for _, key := range []string{"created", "age_days", "age_hours", "mtime", "tier_hours", "planned_at"} {
				if x, ok := row.M[key].(int64); ok {
					row.Set(key, float64(x))
				}
			}
		}
	}
	fmt.Fprintln(w, pyJSONIndent2(value))
}
func wtSize(mb int) string {
	if mb >= 1024 {
		return fmt.Sprintf("%.1fG", float64(mb)/1024)
	}
	return fmt.Sprintf("%dM", mb)
}
func printWTAudit(w io.Writer, a worktree.Audit) {
	if len(a.Archives) > 0 {
		fmt.Fprintf(w, "%d archived worktree(s) (restore with `hermes worktree restore <name>`):\n", len(a.Archives))
		for _, arc := range a.Archives {
			age := 0.0
			if arc.Created != 0 {
				age = (float64(time.Now().Unix()) - arc.Created) / 86400
			}
			branch, reason, extra := arc.Text("branch"), arc.Text("reason"), ""
			if branch == "" {
				branch = "detached"
			}
			if reason == "" {
				reason = "?"
			}
			if skipped := len(arc.Skipped()); skipped > 0 {
				extra = fmt.Sprintf(", %d large untracked file(s) not captured", skipped)
			}
			fmt.Fprintf(w, "  %-40s %5.1fd  %s  (%s%s)\n", arc.Name, age, branch, reason, extra)
		}
		fmt.Fprintln(w)
	}
	if len(a.Trees) == 0 && len(a.External) == 0 {
		fmt.Fprintln(w, "No worktrees under .worktrees/ — nothing to reclaim.")
		return
	}
	if len(a.Trees) > 0 {
		size := func(t worktree.Tree) int {
			if t.SizeMB == nil {
				return 0
			}
			return *t.SizeMB
		}
		sort.SliceStable(a.Trees, func(i, j int) bool { return size(a.Trees[i]) > size(a.Trees[j]) })
		total, reapable := 0, 0
		fmt.Fprintf(w, "%-32s %6s %6s %-13s REASON\n", "TREE", "AGE", "SIZE", "VERDICT")
		for _, t := range a.Trees {
			total += size(t)
			if strings.HasPrefix(t.Verdict, "reap") {
				reapable += size(t)
			}
			label := "?"
			if t.SizeMB != nil {
				label = wtSize(*t.SizeMB)
			}
			fmt.Fprintf(w, "%-32.32s %5.1fd %6s %-13s %s\n", t.Name, t.AgeDays, label, t.Verdict, t.Reason)
		}
		fmt.Fprintf(w, "\n%d tree(s), %s total — %s reclaimable now via `hermes worktree prune`.\n", len(a.Trees), wtSize(total), wtSize(reapable))
	}
	if len(a.External) > 0 {
		fmt.Fprintf(w, "\n%d externally-registered worktree(s) (never touched by prune):\n", len(a.External))
		stale := false
		for _, e := range a.External {
			status, branch := "ok", e.Branch
			if branch == "" {
				branch = "?"
			}
			if e.Missing {
				status = "MISSING"
				stale = stale || !e.Locked
			} else if e.Locked {
				status = "locked"
			}
			fmt.Fprintf(w, "  %s  [%s]  %s\n", e.Path, branch, status)
		}
		if stale {
			fmt.Fprintln(w, "  Stale registrations (MISSING) are cleaned by `hermes worktree prune` (metadata only).")
		}
	}
	n := 0
	for _, b := range a.Branches {
		if b.Verdict == "delete" {
			n++
		}
	}
	if n > 0 {
		fmt.Fprintf(w, "%d local branch(es) fully merged/patch-equivalent upstream would also be deleted.\n", n)
	}
}
func printWTPrune(w io.Writer, r worktree.Reclaim, opt worktree.Options) {
	if !opt.BranchesOnly {
		fmt.Fprintf(w, "%-40s %7s  %-20s REASON\n", "TREE", "IDLE", "DECISION")
		sort.SliceStable(r.Sweep, func(i, j int) bool {
			a, b := r.Sweep[i], r.Sweep[j]
			return a.Action < b.Action || a.Action == b.Action && a.Name < b.Name
		})
		counts := map[string]int{}
		for _, d := range r.Sweep {
			fmt.Fprintf(w, "%-40.40s %6.1fh  %-20s %s\n", d.Name, d.AgeHours, d.Action, d.Reason)
			counts[d.Action]++
		}
		var totals []string
		for _, key := range slices.Sorted(maps.Keys(counts)) {
			totals = append(totals, fmt.Sprintf("%s=%d", key, counts[key]))
		}
		if len(totals) == 0 {
			totals = append(totals, "nothing to do")
		}
		fmt.Fprintf(w, "Sweep totals: %s\n\n", strings.Join(totals, ", "))
		if len(r.Preserved) > 0 {
			fmt.Fprintf(w, "Preserved %d tree(s) with real work:\n", len(r.Preserved))
			for _, t := range r.Preserved {
				fmt.Fprintf(w, "  %s: %s\n", t.Name, t.Reason)
			}
		}
	}
	if len(r.Actions) == 0 {
		fmt.Fprintln(w, "Nothing to reclaim — all trees/branches carry real work or are in use.")
		return
	}
	fmt.Fprintln(w, "Attended reclaim (`hermes worktree prune` only; the automatic sweep is the table above):")
	for _, line := range r.Actions {
		fmt.Fprintln(w, "  "+line)
	}
	verb := "done"
	if opt.DryRun {
		verb = "planned"
	}
	fmt.Fprintf(w, "%d action(s) %s.\n", len(r.Actions), verb)
}
