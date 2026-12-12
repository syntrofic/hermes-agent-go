package worktree

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// Review is scoped to a single dashboard request. Reuse the repository's
// noninteractive environment and filter overrides across related Git probes.
type Review struct {
	repo    *Repo
	env     map[string]string
	Allowed func(string) bool
}
type reviewObject = map[string]any

func OpenReview(dir, home string, allowed func(string) bool) (*Review, error) {
	repo := New(dir, home)
	env := repo.repoEnv(dir)
	if env == nil {
		return nil, errors.New("could not verify Git filters")
	}
	configOverride(env, "core.hooksPath", os.DevNull)
	configOverride(env, "core.fsmonitor", "false")
	configOverride(env, "commit.gpgSign", "false")
	delete(env, "GIT_EXTERNAL_DIFF")
	v := &Review{repo, env, allowed}
	if root := v.line("rev-parse", "--show-toplevel"); root != "" {
		if !v.pathOK(root) || !inside(root, dir) {
			return nil, errors.New("repository outside workspace")
		}
		repo.Root = root
	}
	return v, nil
}

func (v *Review) run(args ...string) gitResult {
	return v.repo.probe(v.repo.Root, v.env, nil, 30, args...)
}
func (v *Review) out(args ...string) string {
	r := v.run(args...)
	if !r.ok() {
		return ""
	}
	return r.stdout
}
func (v *Review) line(args ...string) string { return strings.TrimSpace(v.out(args...)) }
func (v *Review) OriginHead() string {
	return v.line("symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD")
}
func (v *Review) defaultBranch() string {
	if head := v.OriginHead(); head != "" && head != "origin/HEAD" {
		return strings.TrimPrefix(head, "origin/")
	}
	for _, ref := range []string{"refs/heads/main", "refs/heads/master", "refs/remotes/origin/main", "refs/remotes/origin/master"} {
		if v.run("show-ref", "--verify", "--quiet", ref).ok() {
			return filepath.Base(ref)
		}
	}
	return ""
}
func (v *Review) branchBase() string {
	for _, ref := range []string{v.OriginHead(), "origin/main", "origin/master", "main", "master"} {
		if ref == "" {
			continue
		}
		if base := v.line("merge-base", "HEAD", ref); base != "" {
			return base
		}
	}
	return ""
}

type change struct {
	path, code                              string
	staged, unstaged, untracked, conflicted bool
}

func (v *Review) pathOK(path string) bool {
	if !filepath.IsAbs(path) {
		path = filepath.Join(v.repo.Root, path)
	}
	return v.Allowed == nil || v.Allowed(path)
}

func (v *Review) changes() (reviewObject, []change) {
	r := v.run("status", "--porcelain=v2", "--branch", "-z")
	if !r.ok() {
		return nil, nil
	}
	status := reviewObject{"branch": nil, "detached": false, "ahead": 0, "behind": 0}
	var changes []change
	records := strings.Split(r.stdout, "\x00")
	for i := 0; i < len(records); i++ {
		rec := records[i]
		if len(rec) < 2 {
			continue
		}
		if h, ok := strings.CutPrefix(rec, "# branch.head "); ok {
			if h == "(detached)" {
				status["detached"] = true
			} else {
				status["branch"] = h
			}
			continue
		}
		if ab, ok := strings.CutPrefix(rec, "# branch.ab "); ok {
			for _, word := range strings.Fields(ab) {
				n, _ := strconv.Atoi(word[1:])
				if word[0] == '+' {
					status["ahead"] = n
				} else if word[0] == '-' {
					status["behind"] = n
				}
			}
			continue
		}
		var item change
		switch rec[0] {
		case '?':
			item = change{path: rec[2:], code: "?", untracked: true, unstaged: true}
		case '1', '2', 'u':
			fields := map[byte]int{'1': 9, '2': 10, 'u': 11}[rec[0]]
			f := strings.SplitN(rec, " ", fields)
			if len(f) != fields || len(f[1]) != 2 {
				continue
			}
			if rec[0] == '2' {
				i++
			}
			item.path = f[fields-1]
			if rec[0] == 'u' {
				item.code = "U"
				item.conflicted = true
			} else {
				xy := f[1]
				item.staged = xy[0] != '.' && xy[0] != '?'
				item.unstaged = xy[1] != '.' && xy[1] != '?'
				item.code = xy[:1]
				if item.code == "." {
					item.code = xy[1:]
				}
				if item.code == "." {
					item.code = "M"
				}
			}
		default:
			continue
		}
		if v.pathOK(item.path) {
			changes = append(changes, item)
		}
	}
	return status, changes
}

type fileStats struct{ added, removed int }

func (v *Review) stats(args ...string) map[string]fileStats {
	data := v.out(append([]string{"diff", "--no-ext-diff", "--no-textconv", "--numstat", "-z"}, args...)...)
	parts := strings.Split(data, "\x00")
	result := map[string]fileStats{}
	for i := 0; i < len(parts); i++ {
		f := strings.SplitN(parts[i], "\t", 3)
		if len(f) != 3 {
			continue
		}
		name := f[2]
		if name == "" && i+2 < len(parts) {
			i += 2
			name = parts[i]
		}
		if !v.pathOK(name) {
			continue
		}
		plus, _ := strconv.Atoi(f[0])
		minus, _ := strconv.Atoi(f[1])
		result[name] = fileStats{plus, minus}
	}
	return result
}
func (v *Review) untrackedLines(rel string) int {
	if !v.pathOK(rel) || !filepath.IsLocal(rel) {
		return 0
	}
	f, e := os.OpenFile(filepath.Join(v.repo.Root, rel), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return 0
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return 0
	}
	b, e := io.ReadAll(io.LimitReader(f, 1<<20))
	if e != nil || bytes.IndexByte(b, 0) >= 0 {
		return 0
	}
	n := bytes.Count(b, []byte{'\n'})
	if len(b) > 0 && b[len(b)-1] != '\n' {
		n++
	}
	return n
}
func (v *Review) Status() reviewObject {
	out, changes := v.changes()
	if out == nil {
		return nil
	}
	out["defaultBranch"] = nil
	if name := v.defaultBranch(); name != "" {
		out["defaultBranch"] = name
	}
	files := []reviewObject{}
	counts := map[string]int{}
	added, removed := 0, 0
	for _, n := range v.stats("HEAD") {
		added += n.added
		removed += n.removed
	}
	for i, c := range changes {
		meta := reviewObject{"path": c.path, "staged": c.staged, "unstaged": c.unstaged, "untracked": c.untracked, "conflicted": c.conflicted}
		if i < 200 {
			files = append(files, meta)
		}
		if i < 500 && c.untracked {
			added += v.untrackedLines(c.path)
		}
		for k, v := range meta {
			if v == true {
				counts[k]++
			}
		}
	}
	for _, k := range []string{"staged", "unstaged", "untracked", "conflicted"} {
		out[k] = counts[k]
	}
	out["changed"], out["files"], out["added"], out["removed"] = len(changes), files, added, removed
	return out
}

func (v *Review) List(scope, base string) reviewObject {
	rows := []reviewObject{}
	result := reviewObject{"files": rows, "base": nil}
	add := func(name, code string, staged bool, n fileStats) {
		if code == "?" && n.added == 0 && n.removed == 0 {
			n.added = v.untrackedLines(name)
		}
		rows = append(rows, reviewObject{"path": name, "status": code, "staged": staged, "added": n.added, "removed": n.removed})
	}
	if scope == "lastTurn" || scope == "branch" {
		if scope == "branch" {
			base = v.branchBase()
		}
		if base == "" || !reviewRef(base) {
			return result
		}
		result["base"] = base
		target := base
		if scope == "branch" {
			target += "...HEAD"
		}
		stats := v.stats(target)
		for name, n := range stats {
			add(name, "M", false, n)
		}
		if scope == "lastTurn" {
			_, changes := v.changes()
			for _, c := range changes {
				if _, ok := stats[c.path]; !ok && c.untracked {
					add(c.path, "?", false, fileStats{})
				}
			}
		}
	} else {
		_, changes := v.changes()
		staged, unstaged := v.stats("--cached"), v.stats()
		for _, c := range changes {
			a, b := staged[c.path], unstaged[c.path]
			add(c.path, c.code, c.staged, fileStats{a.added + b.added, a.removed + b.removed})
		}
	}
	slices.SortFunc(rows, func(a, b reviewObject) int { return strings.Compare(a["path"].(string), b["path"].(string)) })
	result["files"] = rows
	return result
}
func reviewRef(ref string) bool {
	return ref != "" && !strings.HasPrefix(ref, "-") && !strings.ContainsAny(ref, "\x00\n\r:")
}
func (v *Review) RevParse(ref string) any {
	if ref == "" {
		ref = "HEAD"
	}
	if !reviewRef(ref) {
		return nil
	}
	if value := v.line("rev-parse", "--verify", "--end-of-options", ref); value != "" {
		return value
	}
	return nil
}

func (v *Review) target(raw string) (string, error) {
	if !filepath.IsAbs(raw) {
		raw = filepath.Join(v.repo.Root, raw)
	}
	path := filepath.Clean(raw)
	root := v.line("rev-parse", "--show-toplevel")
	if root == "" || !inside(root, path) || !v.pathOK(path) {
		return "", errors.New("file outside repository")
	}
	if st, err := os.Lstat(path); err == nil && !st.Mode().IsRegular() {
		return "", errors.New("Expected a single file, not a directory")
	}
	return path, nil
}

func (v *Review) Diff(file, scope, base string, staged, vsHead bool) (string, error) {
	path, err := v.target(file)
	if err != nil {
		return "", err
	}
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-renames"}
	switch {
	case vsHead:
		args = append(args, "HEAD")
	case scope == "branch":
		ref := v.branchBase()
		if ref == "" {
			return "", nil
		}
		args = append(args, ref+"...HEAD")
	case scope == "lastTurn":
		if !reviewRef(base) {
			return "", nil
		}
		args = append(args, base)
	case staged:
		args = append(args, "--cached")
	}
	spec := ":(literal)" + path
	data := v.out(append(args, "--", spec)...)
	if strings.TrimSpace(data) != "" || !vsHead && (scope == "branch" || scope == "lastTurn" || staged) {
		return data, nil
	}
	if vsHead && !strings.HasPrefix(v.line("status", "--porcelain", "--", spec), "??") {
		return "", nil
	}
	if st, e := os.Lstat(path); e == nil && st.Mode().IsRegular() {
		r := v.run("diff", "--no-ext-diff", "--no-textconv", "--no-index", "--", os.DevNull, path)
		if r.code == 1 {
			return r.stdout, nil
		}
	}
	return "", nil
}

func (v *Review) CommitContext() reviewObject {
	status, changes := v.changes()
	if status == nil {
		return reviewObject{"diff": "", "recent": ""}
	}
	staged := false
	var newFiles, allowed []string
	for _, c := range changes {
		if c.staged {
			staged = true
		}
		if c.untracked {
			newFiles = append(newFiles, c.path)
		} else {
			allowed = append(allowed, ":(literal)"+c.path)
		}
	}
	mode := "HEAD"
	if staged {
		mode = "--cached"
	}
	diff := ""
	if len(allowed) > 0 {
		diff = v.out(append([]string{"diff", "--no-ext-diff", "--no-textconv", mode, "--"}, allowed...)...)
	}
	if r := []rune(diff); len(r) > 120000 {
		diff = string(r[:120000]) + fmt.Sprintf("\n# diff truncated: %d chars omitted\n", len(r)-120000)
	}
	if len(newFiles) > 0 {
		diff += "\n# New (untracked) files:\n"
		for _, file := range newFiles[:min(len(newFiles), 80)] {
			diff += "#   " + file + "\n"
		}
		if len(newFiles) > 80 {
			diff += fmt.Sprintf("#   ... %d more omitted\n", len(newFiles)-80)
		}
	}
	return reviewObject{"diff": diff, "recent": v.line("log", "-n", "10", "--pretty=format:%s")}
}
