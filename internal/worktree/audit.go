package worktree

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

var protected = map[string]bool{"main": true, "master": true, "develop": true, "dev": true, "trunk": true}
var kanban = regexp.MustCompile(`^t_[0-9a-f]+$`)
var oid = regexp.MustCompile(`^([a-f0-9]{40}|[a-f0-9]{64})$`)

type Tree struct {
	Name      string   `json:"name"`
	Path      string   `json:"path"`
	Branch    string   `json:"branch"`
	AgeDays   float64  `json:"age_days"`
	SizeMB    *int     `json:"size_mb"`
	Verdict   string   `json:"verdict"`
	Reason    string   `json:"reason"`
	Untracked []string `json:"untracked"`
	head      string
}
type Branch struct {
	Name    string `json:"name"`
	Verdict string `json:"verdict"`
	Reason  string `json:"reason"`
	tip     string
}
type External struct {
	Path    string `json:"path"`
	Branch  string `json:"branch"`
	Locked  bool   `json:"locked"`
	Missing bool   `json:"missing"`
}
type Audit struct {
	Repo     string     `json:"repo"`
	Trees    []Tree     `json:"trees"`
	External []External `json:"external_trees"`
	Branches []Branch   `json:"branches"`
	Archives []Archive  `json:"archives"`
}
type registration struct {
	path, head, branch, lock string
	locked                   bool
}

func (r *Repo) registrations() ([]registration, bool) {
	result := r.git(r.Root, "worktree", "list", "--porcelain")
	if !result.ok() {
		return nil, false
	}
	var list []registration
	var rec registration
	for _, line := range strings.Split(result.stdout+"\n", "\n") {
		field, value, _ := strings.Cut(line, " ")
		switch field {
		case "worktree":
			rec.path = value
		case "HEAD":
			rec.head = value
		case "branch":
			rec.branch = strings.TrimPrefix(value, "refs/heads/")
		case "locked":
			rec.locked = true
			rec.lock = value
		case "":
			if rec.path != "" {
				list = append(list, rec)
			}
			rec = registration{}
		}
	}
	return list, len(list) > 0
}
func (r *Repo) external() []External {
	records, _ := r.registrations()
	result := []External{}
	root, managed := real(r.Root), real(r.managed())
	for _, reg := range records {
		path := real(reg.path)
		if path == root || inside(managed, path) {
			continue
		}
		branch := reg.branch
		if branch == "" && reg.head != "" {
			branch = "detached @" + reg.head[:min(10, len(reg.head))]
		}
		result = append(result, External{reg.path, branch, reg.locked, !exists(reg.path)})
	}
	return result
}

func (r *Repo) trunk(path string) string {
	for _, ref := range []string{"origin/HEAD", "origin/main", "origin/master"} {
		if r.out(path, "rev-parse", "--verify", "--quiet", ref) != "" {
			return ref
		}
	}
	remotes := r.git(path, "for-each-ref", "--format=%(refname)", "refs/remotes")
	if !remotes.ok() || remotes.trim() != "" {
		return ""
	}
	for _, name := range []string{"main", "master"} {
		if r.out(path, "rev-parse", "--verify", "--quiet", "refs/heads/"+name) != "" {
			return name
		}
	}
	if records, ok := r.registrations(); ok {
		return records[0].branch
	}
	return ""
}

func (r *Repo) equivalent(path, base, branch string, limit int) (bool, string) {
	if base == "" || strings.HasPrefix(base, "-") || strings.HasPrefix(branch, "-") {
		return false, "could not verify (git cherry failed)"
	}
	result := r.git(path, "rev-list", "--count", base+".."+branch)
	n, err := strconv.Atoi(result.trim())
	if !result.ok() || err != nil {
		return false, "could not verify (git cherry failed)"
	}
	if n == 0 {
		return true, "no commits beyond " + base
	}
	if n > limit {
		return false, fmt.Sprintf("%d commits ahead (stale-base lane)", n)
	}
	cherry := r.run(path, nil, nil, 30, "cherry", base, branch)
	if !cherry.ok() {
		return false, "could not verify (git cherry failed)"
	}
	lines := fields(cherry.stdout)
	unique, allMinus := 0, len(lines) > 0
	for _, line := range lines {
		if strings.HasPrefix(line, "+") {
			unique++
		}
		if !strings.HasPrefix(line, "-") {
			allMinus = false
		}
	}
	if allMinus {
		return true, "all commits patch-equivalent upstream"
	}
	return false, fmt.Sprintf("%d unique commit(s) not upstream", unique)
}

func (r *Repo) branches() []Branch {
	result := []Branch{}
	base := r.trunk(r.Root)
	if base == "" {
		return result
	}
	regs, ok := r.registrations()
	if !ok {
		return result
	}
	active, merged := map[string]bool{}, map[string]bool{}
	for _, entry := range regs {
		active[entry.branch] = true
	}
	list := r.git(r.Root, "branch", "--format=%(refname:short)%00%(objectname)")
	if !list.ok() {
		return result
	}
	for _, name := range fields(r.out(r.Root, "branch", "--merged", base, "--format=%(refname:short)")) {
		merged[name] = true
	}
	for _, line := range fields(list.stdout) {
		name, sha, found := strings.Cut(line, "\x00")
		if !found || name == "" || !oid.MatchString(sha) {
			continue
		}
		b := Branch{Name: name, tip: sha, Verdict: "keep", Reason: "protected or checked out"}
		if !protected[name] && !active[name] {
			if merged[name] {
				b.Verdict = "delete"
				b.Reason = "fully merged into " + base
			} else if ok, why := r.equivalent(r.Root, base, name, 50); ok {
				b.Verdict = "delete"
				b.Reason = why
			} else {
				b.Reason = why
			}
		}
		result = append(result, b)
	}
	return result
}
func (r *Repo) remoteHeads() map[string]string {
	if r.out(r.Root, "remote", "get-url", "origin") == "" {
		return nil
	}
	res := r.run(r.Root, nil, nil, 20, "ls-remote", "--heads", "origin")
	if !res.ok() {
		return nil
	}
	out := map[string]string{}
	for _, line := range fields(res.stdout) {
		sha, ref, ok := strings.Cut(line, "\t")
		if ok && oid.MatchString(sha) {
			out[strings.TrimPrefix(ref, "refs/heads/")] = sha
		}
	}
	return out
}
func (r *Repo) publishState(t Tree, remote map[string]string, maxAhead int) string {
	refs := r.git(t.Path, "for-each-ref", "--format=%(refname)", "refs/remotes")
	if !refs.ok() || !oid.MatchString(t.head) {
		return "unpushed"
	}
	baseline := "--remotes"
	base := r.trunk(t.Path)
	if refs.trim() == "" {
		baseline = base
	}
	if baseline == "" {
		return "unpushed"
	}
	res := r.git(t.Path, "log", "--oneline", "HEAD", "--not", baseline)
	if res.ok() && res.trim() == "" {
		return "reap"
	}
	if merged, _ := r.equivalent(t.Path, base, "HEAD", maxAhead); merged {
		return "reap"
	}
	if t.Branch != "" && remote[t.Branch] == t.head {
		return "reap-keep-branch"
	}
	return "unpushed"
}

func (r *Repo) size(path string) *int {
	res := proc.Run(context.Background(), proc.Cmd{Argv: []string{"du", "-sm", path}, Env: proc.EnvList(r.env), Timeout: 30 * time.Second, MaxOutput: 8192})
	parts := strings.Fields(string(res.Stdout))
	if res.ExitCode != 0 || len(parts) == 0 {
		return nil
	}
	n, err := strconv.Atoi(parts[0])
	if err != nil {
		return nil
	}
	return &n
}
func (r *Repo) candidates(sizes bool) []Tree {
	trees := []Tree{}
	if symlink(r.managed()) {
		return trees
	}
	entries, _ := os.ReadDir(r.managed())
	now := r.now()
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		path := filepath.Join(r.managed(), entry.Name())
		tree := Tree{Name: entry.Name(), Path: path, AgeDays: now.Sub(info.ModTime()).Hours() / 24, Untracked: []string{}, Verdict: "keep"}
		if sizes {
			tree.SizeMB = r.size(path)
		}
		trees = append(trees, tree)
	}
	return trees
}
func (r *Repo) dirty(path string) (bool, []string) {
	status := r.git(path, "status", "--porcelain", "--untracked-files=normal", "-z")
	if !status.ok() {
		return true, nil
	}
	untracked := []string{}
	for _, rec := range strings.Split(status.stdout, "\x00") {
		if rec == "" {
			continue
		}
		if !strings.HasPrefix(rec, "?? ") || !filepath.IsLocal(rec[3:]) {
			return true, nil
		}
		untracked = append(untracked, rec[3:])
	}
	edits, err := r.hiddenEdits(path)
	if err != nil || len(edits) > 0 {
		return true, nil
	}
	return false, untracked
}

func (r *Repo) classify(t *Tree, regs []registration, heads map[string]string) {
	t.Branch = r.out(t.Path, "branch", "--show-current")
	if kanban.MatchString(t.Name) {
		t.Reason = "kanban task tree (owned by kanban gc)"
		return
	}
	reg, valid := r.managedRegistration(t.Path, regs)
	if !valid {
		t.Reason = "not a registered worktree of this repository"
		return
	}
	t.head = reg.head
	if r.lockState(reg) == "live" {
		t.Reason = "in use by a running hermes session"
		return
	}
	tracked, untracked := r.dirty(t.Path)
	if tracked {
		t.Reason = "uncommitted tracked changes (real work)"
		return
	}
	verdict := r.publishState(*t, heads, 50)
	if verdict == "unpushed" {
		t.Reason = "unpushed commits not found upstream"
		return
	}
	if _, why := r.blocker(t.Path, false, nil); why != "" {
		t.Reason = why
		return
	}
	t.Verdict, t.Untracked = verdict, untracked
	t.Reason = "clean and fully merged/pushed"
	if verdict == "reap-keep-branch" {
		t.Reason = "pushed to origin (open-PR lane); branch kept"
	}
	if len(untracked) > 0 {
		if verdict == "reap" {
			t.Verdict = "reap-archive"
			t.Reason = "merged/pushed"
		}
		t.Reason += fmt.Sprintf("; %d untracked file(s) will be archived", len(untracked))
	}
}
func (r *Repo) trees(sizes bool, older *float64) []Tree {
	list := r.candidates(sizes)
	if len(list) == 0 {
		return list
	}
	regs, _ := r.registrations()
	heads := r.remoteHeads()
	for i := range list {
		t := &list[i]
		r.classify(t, regs, heads)
		if older != nil && strings.HasPrefix(t.Verdict, "reap") && t.AgeDays < *older {
			t.Verdict = "keep"
			t.Reason = fmt.Sprintf("reapable but only %.1fd old (--older-than %g)", t.AgeDays, *older)
			t.Untracked = []string{}
		}
	}
	return list
}
func (r *Repo) List(older *float64) Audit {
	return Audit{r.Root, r.trees(true, older), r.external(), r.branches(), r.Archives()}
}
