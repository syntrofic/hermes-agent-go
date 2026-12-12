package worktree

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

type Settings struct {
	ArchiveDirty                         bool
	MaxFileMB, RetentionDays, MaxTotalGB float64
}

func (s Settings) classic() bool { return !s.ArchiveDirty && s.MaxTotalGB == 0 }
func (r *Repo) Settings() Settings {
	s := Settings{ArchiveDirty: true, MaxFileMB: 50, RetentionDays: 30}
	cfg, err := config.LoadUser(filepath.Join(r.Home, "config.yaml"))
	if err != nil || cfg == nil {
		return s
	}
	section, _ := cfg.M["worktrees"].(*pyval.Map)
	if section == nil {
		return s
	}
	if value, ok := section.M["archive_dirty"].(bool); ok {
		s.ArchiveDirty = value
	}
	for k, v := range map[string]*float64{"archive_max_file_mb": &s.MaxFileMB, "archive_retention_days": &s.RetentionDays, "max_total_gb": &s.MaxTotalGB} {
		if n, err := strconv.ParseFloat(fmt.Sprint(section.M[k]), 64); err == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
			*v = max(n, 0)
		}
	}
	return s
}

type Decision struct {
	Name      string  `json:"name"`
	Path      string  `json:"path"`
	Action    string  `json:"action"`
	Reason    string  `json:"reason"`
	AgeHours  float64 `json:"age_hours"`
	Branch    *string `json:"branch"`
	MTime     float64 `json:"mtime"`
	Force     bool    `json:"force"`
	Verdict   string  `json:"verdict"`
	LockState *string `json:"lock_state"`
	SizeMB    *int    `json:"size_mb"`
	TierHours float64 `json:"tier_hours"`
	PlannedAt float64 `json:"planned_at"`
	tree      Tree
}

func tier(name string) float64 {
	if strings.HasPrefix(name, "hermes-") || strings.HasPrefix(name, "subagent-") {
		return 24
	}
	return 72
}
func (d Decision) destructive() bool {
	return d.Action == "remove" || d.Action == "remove-keep-branch" || d.Action == "archive-remove"
}

func (r *Repo) lastActivity(path string) float64 {
	now := epoch(r.now())
	gd := r.out(path, "rev-parse", "--absolute-git-dir")
	if gd == "" {
		return now
	}
	res := r.run(path, nil, nil, 60, "status", "--porcelain", "-z", "-uall", "--no-renames")
	if !res.ok() {
		return now
	}
	candidates := []string{filepath.Join(gd, "HEAD"), filepath.Join(gd, "logs", "HEAD")}
	for _, file := range strings.Split(res.stdout, "\x00") {
		if len(file) <= 3 {
			continue
		}
		if !filepath.IsLocal(file[3:]) {
			return now
		}
		item := filepath.Join(path, file[3:])
		parent := filepath.Dir(item)
		for parent != path && inside(path, parent) && !exists(parent) {
			parent = filepath.Dir(parent)
		}
		candidates = append(candidates, item, parent)
	}
	var latest float64
	for _, file := range candidates {
		if st, err := os.Lstat(file); err == nil {
			latest = max(latest, epoch(st.ModTime()))
		}
	}
	return latest
}

func (r *Repo) archiveGate(path string, maxMB float64) (string, string) {
	large, err := r.oversized(path, maxMB)
	if err != nil {
		return "keep-unarchivable", err.Error()
	}
	if edits, err := r.hiddenEdits(path); err != nil {
		return "keep-unarchivable", err.Error()
	} else if len(edits) > 0 {
		return "keep-unarchivable", "hidden index changes: " + named(edits)
	}
	return r.blocker(path, true, large)
}
func pidsReason(pids []int) string {
	var names []string
	for _, pid := range pids[:min(len(pids), 5)] {
		names = append(names, strconv.Itoa(pid))
	}
	return "in use by pid " + strings.Join(names, ", ")
}
func roundHour(n float64) float64 { return math.RoundToEven(n*10) / 10 }

func (r *Repo) Plan(s Settings, older *float64) []Decision {
	now := epoch(r.now())
	plan := []Decision{}
	trees := r.candidates(false)
	if len(trees) == 0 {
		return plan
	}
	pins := r.pins()
	var old []Decision
	var paths []string
	for _, t := range trees {
		st, err := os.Stat(t.Path)
		if err != nil {
			continue
		}
		mtime := epoch(st.ModTime())
		age := (now - mtime) / 3600
		d := Decision{Name: t.Name, Path: t.Path, AgeHours: roundHour(age), tree: t}
		limit := tier(t.Name)
		if kanban.MatchString(t.Name) {
			d.Action, d.Reason = "skip-kanban", "owned by kanban gc"
		} else if pin := pinReason(t.Path, pins); pin != "" {
			d.Action, d.Reason = "skip-resumable", pin
		} else if age < limit {
			d.Action, d.Reason = "skip-young", "younger than its age tier"
		} else {
			d.MTime, d.Force, d.TierHours, d.PlannedAt = mtime, age >= limit*3, limit, now
			old = append(old, d)
			paths = append(paths, d.Path)
			continue
		}
		plan = append(plan, d)
	}
	if len(old) == 0 {
		return plan
	}
	regs, _ := r.registrations()
	heads := r.remoteHeads()
	live := r.livePIDs(paths)
	for _, d := range old {
		reg, ok := r.managedRegistration(d.Path, regs)
		if !ok {
			d.Action, d.Reason = "keep-unarchivable", "not a registered worktree of this repository"
			plan = append(plan, d)
			continue
		}
		d.tree.head, d.tree.Branch = reg.head, reg.branch
		dirty, untracked := r.dirty(d.Path)
		if dirty || len(untracked) > 0 {
			d.Verdict = "dirty"
		} else {
			d.Verdict = r.publishState(d.tree, heads, 20)
		}
		lock := r.lockState(reg)
		if lock != "" {
			d.LockState = &lock
		}
		if lock == "live" && strings.HasPrefix(d.Verdict, "reap") {
			d.Verdict = "locked-live"
		}
		switch {
		case len(live[d.Path]) > 0:
			d.Action, d.Reason = "skip-live-process", pidsReason(live[d.Path])
		case lock == "live":
			d.Action, d.Reason = "skip-live-lock", "lock owner still running"
		case d.Verdict == "dirty" || d.Verdict == "unpushed":
			reason := "uncommitted changes"
			if d.Verdict == "unpushed" {
				reason = "unpushed commits"
			}
			d.Action, d.Reason = "keep-"+d.Verdict, reason
			if !s.classic() {
				active := r.lastActivity(d.Path)
				hours := (now - active) / 3600
				if active > 0 {
					d.AgeHours = min(d.AgeHours, roundHour(hours))
				}
				if hours < d.TierHours {
					d.Action, d.Reason = "skip-young", fmt.Sprintf("%s; last activity %.1fh ago", reason, hours)
				} else if s.ArchiveDirty {
					if action, why := r.archiveGate(d.Path, s.MaxFileMB); action != "" {
						d.Action, d.Reason = action, why
					} else {
						d.Action = "archive-remove"
					}
				}
			}
		default:
			if action, why := r.blocker(d.Path, false, nil); action != "" {
				d.Action, d.Reason = action, why
			} else if d.Verdict == "reap-keep-branch" {
				d.Action, d.Reason = "remove-keep-branch", "pushed to origin; branch kept"
			} else {
				d.Action, d.Reason = "remove", "clean and merged/pushed"
			}
		}
		plan = append(plan, d)
	}
	if s.MaxTotalGB > 0 {
		eligible := []*Decision{}
		total := 0
		for i := range plan {
			d := &plan[i]
			if d.Action != "keep-dirty" && d.Action != "keep-unpushed" {
				continue
			}
			d.SizeMB = r.size(d.Path)
			if d.SizeMB == nil {
				d.SizeMB = new(int)
			}
			total += *d.SizeMB
			eligible = append(eligible, d)
		}
		sort.SliceStable(eligible, func(i, j int) bool { return eligible[i].MTime < eligible[j].MTime })
		for _, d := range eligible {
			if float64(total) <= s.MaxTotalGB*1024 {
				break
			}
			if action, why := r.archiveGate(d.Path, s.MaxFileMB); action != "" {
				d.Action, d.Reason = action, why
				continue
			}
			d.Action, d.Reason = "archive-remove", fmt.Sprintf("%s; over worktrees.max_total_gb=%g", d.Reason, s.MaxTotalGB)
			total -= *d.SizeMB
		}
	}
	if older != nil {
		for i := range plan {
			d := &plan[i]
			if d.destructive() && d.AgeHours < *older*24 {
				d.Action, d.Reason = "skip-young", fmt.Sprintf("idle %.1fh (--older-than %g)", d.AgeHours, *older)
			}
		}
	}
	return plan
}

func (r *Repo) recheck(t Tree, since float64) (registration, string) {
	regs, _ := r.registrations()
	reg, ok := r.managedRegistration(t.Path, regs)
	if !ok || reg.head != t.head || reg.branch != t.Branch {
		return reg, "checkout changed"
	}
	if pin := pinReason(t.Path, r.pins()); pin != "" {
		return reg, pin
	}
	if r.lockState(reg) == "live" {
		return reg, "lock owner still running"
	}
	if pids := r.livePIDs([]string{t.Path})[t.Path]; len(pids) > 0 {
		return reg, pidsReason(pids)
	}
	if since > 0 {
		if active := r.lastActivity(t.Path); active >= since {
			return reg, fmt.Sprintf("changed %.0fs ago", max(0, epoch(r.now())-active))
		}
	}
	return reg, ""
}
func (r *Repo) remove(t Tree, reg registration, keepBranch bool) error {
	if reg.locked {
		if r.lockState(reg) != "dead" {
			return fmt.Errorf("locked")
		}
		if cmd := r.git(r.Root, "worktree", "unlock", t.Path); !cmd.ok() {
			return cmd.err()
		}
	}
	if cmd := r.run(r.Root, nil, nil, 60, "worktree", "remove", "--force", t.Path); !cmd.ok() {
		return cmd.err()
	}
	if !keepBranch && t.Branch != "" && !protected[t.Branch] {
		_ = r.deleteBranch(t.Branch, t.head)
	}
	return nil
}
func (r *Repo) deleteBranch(branch, tip string) error {
	if branch == "" || protected[branch] || !oid.MatchString(tip) {
		return fmt.Errorf("protected branch")
	}
	regs, ok := r.registrations()
	if !ok {
		return fmt.Errorf("cannot verify checked-out branches")
	}
	for _, reg := range regs {
		if reg.branch == branch {
			return fmt.Errorf("branch is checked out")
		}
	}
	// Compare-and-delete the audited tip; a concurrent commit must survive.
	return r.git(r.Root, "update-ref", "-d", "refs/heads/"+branch, tip).err()
}

func (r *Repo) execute(plan []Decision, s Settings) []string {
	result := []string{}
	for _, d := range plan {
		if !d.destructive() {
			continue
		}
		since := d.PlannedAt
		if d.Action == "archive-remove" {
			since = min(since, epoch(r.now())-d.TierHours*3600)
		}
		reg, why := r.recheck(d.tree, since)
		if why != "" {
			continue
		}
		if d.Action != "archive-remove" {
			if dirty, other := r.dirty(d.Path); dirty || len(other) > 0 {
				continue
			}
			if _, blocked := r.blocker(d.Path, false, nil); blocked != "" {
				continue
			}
			if r.publishState(d.tree, r.remoteHeads(), 20) != d.Verdict {
				continue
			}
			_ = r.remove(d.tree, reg, d.Action == "remove-keep-branch")
			continue
		}
		started := epoch(r.now())
		arc, err := r.snapshot(d.Path, "sweep: "+d.Reason, s.MaxFileMB)
		if err != nil {
			continue
		}
		reg, why = r.recheck(d.tree, started)
		if why == "" && r.staged(d.Path) != arc.Staged {
			why = "staged changes since the snapshot"
		}
		if why == "" {
			_, why = r.archiveGate(d.Path, s.MaxFileMB)
		}
		if why == "" {
			heads := r.remoteHeads()
			keep := heads == nil || heads[reg.branch] != "" || r.out(r.Root, "for-each-ref", "--format=%(refname)", "refs/remotes/*/"+reg.branch) != ""
			if err := r.remove(d.tree, reg, keep); err != nil {
				why = err.Error()
			}
		}
		if why != "" {
			result = append(result, fmt.Sprintf("archived, kept (%s) → %s", why, arc.Ref))
		} else {
			result = append(result, "archived + removed → "+arc.Ref)
		}
	}
	return result
}
