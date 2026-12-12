package worktree

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const archivePrefix = "refs/hermes/archive/"

var unsafeRef = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func refSafe(name string) string {
	safe := strings.Trim(unsafeRef.ReplaceAllString(name, "-"), "-.")
	if safe == "" {
		return "tree"
	}
	return strings.TrimSuffix(strings.ReplaceAll(safe, "..", "-"), ".lock")
}

type Skipped struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}
type Archive struct {
	Ref     string         `json:"ref"`
	Name    string         `json:"name"`
	SHA     string         `json:"sha"`
	Created float64        `json:"created"`
	Meta    map[string]any `json:"meta"`
	Staged  string         `json:"staged"`
}
type Restoration struct {
	Ref, Path, Head, Branch string
	Detached                bool
	Skipped                 []Skipped
}

func (a Archive) Text(key string) string { value, _ := a.Meta[key].(string); return value }
func (a Archive) Skipped() []Skipped {
	raw, _ := json.Marshal(a.Meta["skipped_untracked"])
	var out []Skipped
	_ = json.Unmarshal(raw, &out)
	return out
}
func (r *Repo) Archives() []Archive {
	list := []Archive{}
	res := r.run(r.Root, nil, nil, 60, "for-each-ref", "--sort=-creatordate", "--format=%(refname)%00%(objectname)%00%(creatordate:unix)%00%(contents:body)%00", archivePrefix)
	if !res.ok() {
		return list
	}
	for _, line := range strings.Split(res.stdout, "\x00\n") {
		parts := strings.Split(line, "\x00")
		if len(parts) < 4 || !strings.HasPrefix(parts[0], archivePrefix) || !oid.MatchString(parts[1]) {
			continue
		}
		meta := map[string]any{}
		if i := strings.IndexByte(parts[3], '{'); i >= 0 {
			if json.Unmarshal([]byte(parts[3][i:]), &meta) != nil || meta == nil {
				meta = map[string]any{}
			}
		}
		created, _ := meta["created"].(float64)
		if created == 0 {
			created, _ = strconv.ParseFloat(parts[2], 64)
		}
		list = append(list, Archive{Ref: parts[0], Name: strings.TrimPrefix(parts[0], archivePrefix), SHA: parts[1], Created: created, Meta: meta})
	}
	return list
}
func (r *Repo) findArchive(name string) (Archive, error) {
	archives := r.Archives()
	for _, a := range archives {
		if a.Name == strings.TrimPrefix(name, archivePrefix) {
			return a, nil
		}
	}
	for _, a := range archives {
		if a.Text("name") == name || a.Name == refSafe(name) {
			return a, nil
		}
	}
	return Archive{}, fmt.Errorf("no archive named %s", name)
}
func (r *Repo) expired(retain float64) []string {
	var actions []string
	if retain <= 0 {
		return nil
	}
	cutoff := epoch(r.now()) - retain*86400
	for _, a := range r.Archives() {
		if a.Created > 0 && a.Created < cutoff && r.git(r.Root, "update-ref", "-d", a.Ref, a.SHA).ok() {
			actions = append(actions, "deleted expired archive "+a.Ref)
		}
	}
	return actions
}
func (r *Repo) oversized(path string, maxMB float64) ([]Skipped, error) {
	rows := r.git(path, "ls-files", "--others", "--exclude-standard", "-z")
	if !rows.ok() {
		return nil, rows.err()
	}
	out := []Skipped{}
	for _, rel := range strings.Split(rows.stdout, "\x00") {
		if rel == "" {
			continue
		}
		if !filepath.IsLocal(rel) {
			return nil, fmt.Errorf("invalid git path")
		}
		if strings.HasSuffix(rel, "/") {
			return nil, fmt.Errorf("untracked embedded repository %s cannot be archived", strings.TrimSuffix(rel, "/"))
		}
		st, err := os.Lstat(filepath.Join(path, rel))
		if err != nil {
			return nil, err
		}
		if maxMB > 0 && float64(st.Size()) > maxMB*1048576 {
			out = append(out, Skipped{rel, st.Size()})
		}
	}
	return out, nil
}

func (r *Repo) archiveEnv(path string) map[string]string {
	env := r.repoEnv(path)
	if env == nil {
		return nil
	}
	for _, kind := range []string{"AUTHOR", "COMMITTER"} {
		env["GIT_"+kind+"_NAME"] = "Hermes worktree archive"
		env["GIT_"+kind+"_EMAIL"] = "hermes-archive@localhost"
	}
	configOverride(env, "core.autocrlf", "false")
	configOverride(env, "core.safecrlf", "false")
	configOverride(env, "core.eol", "lf")
	return env
}

// Prefer Git's empty attribute source. Git releases before 2.40 lack
// this option, so raw blobs are also rehashed or rewritten independently.
func (r *Repo) rawAttrs(path string, env map[string]string, input []byte, args ...string) gitResult {
	empty := r.probe(path, env, []byte{}, 60, "mktree")
	if !empty.ok() {
		return empty
	}
	wrapped := append([]string{"--attr-source", empty.trim()}, args...)
	res := r.probe(path, env, input, 300, wrapped...)
	if !res.ok() && strings.Contains(res.stderr, "attr-source") {
		return r.probe(path, env, input, 300, args...)
	}
	return res
}

func digest(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }
func (r *Repo) staged(path string) string {
	res := r.git(path, "ls-files", "--stage", "-z")
	if !res.ok() {
		return ""
	}
	return digest(res.stdout)
}

// snapshot writes two related commits, retaining both the staged index and the
// worktree. All index mutations target a private temporary GIT_INDEX_FILE.
func (r *Repo) snapshot(path, reason string, maxMB float64) (Archive, error) {
	var zero Archive
	env := r.archiveEnv(path)
	if env == nil {
		return zero, fmt.Errorf("could not verify Git filter configuration")
	}
	large, err := r.oversized(path, maxMB)
	if err != nil {
		return zero, err
	}
	if _, why := r.blocker(path, true, nil); why != "" {
		return zero, fmt.Errorf("%s", why)
	}
	head := r.out(path, "rev-parse", "--verify", "HEAD^{commit}")
	if !oid.MatchString(head) {
		return zero, fmt.Errorf("no commit to archive")
	}
	var branch any
	if b := r.out(path, "symbolic-ref", "--short", "-q", "HEAD"); b != "" {
		branch = b
	}
	gitdir := r.out(path, "rev-parse", "--absolute-git-dir")
	if !filepath.IsAbs(gitdir) {
		return zero, fmt.Errorf("missing git directory")
	}
	tmp, err := os.MkdirTemp(gitdir, "hermes-archive-")
	if err != nil {
		return zero, err
	}
	defer os.RemoveAll(tmp)
	tenv := maps.Clone(env)
	tempIndex := filepath.Join(tmp, "index")
	tenv["GIT_INDEX_FILE"] = tempIndex
	if raw, e := os.ReadFile(filepath.Join(gitdir, "index")); e == nil {
		if err := os.WriteFile(tempIndex, raw, 0600); err != nil {
			return zero, err
		}
	} else if os.IsNotExist(e) {
		if res := r.probe(path, tenv, nil, 60, "read-tree", head); !res.ok() {
			return zero, res.err()
		}
	} else {
		return zero, e
	}
	index := r.probe(path, tenv, nil, 60, "ls-files", "--stage", "-z")
	if !index.ok() {
		return zero, index.err()
	}
	indexTree := r.probe(path, tenv, nil, 60, "write-tree")
	if !indexTree.ok() {
		return zero, indexTree.err()
	}
	specs := []string{":(top)"}
	for _, s := range large {
		specs = append(specs, ":(top,exclude,literal)"+s.Path)
	}
	data := []byte(strings.Join(specs, "\x00") + "\x00")
	if res := r.rawAttrs(path, tenv, data, "add", "-A", "--pathspec-from-file=-", "--pathspec-file-nul"); !res.ok() {
		return zero, res.err()
	}
	if err := r.rehashRaw(path, tenv); err != nil {
		return zero, err
	}
	workTree := r.probe(path, tenv, nil, 60, "write-tree")
	if !workTree.ok() {
		return zero, workTree.err()
	}
	name := filepath.Base(path)
	savedIndex := r.probe(path, env, nil, 60, "commit-tree", indexTree.trim(), "-p", head, "-m", "index of "+name)
	if !savedIndex.ok() {
		return zero, savedIndex.err()
	}
	now := r.now()
	meta := map[string]any{"version": 1, "name": name, "path": path, "repo_root": r.Root, "branch": branch, "head": head, "index_commit": savedIndex.trim(), "created": now.Unix(), "reason": reason, "skipped_untracked": large}
	body, err := json.MarshalIndent(meta, "", " ")
	if err != nil {
		return zero, err
	}
	msg := []byte("hermes worktree archive: " + name + "\n\n" + string(body) + "\n")
	commit := r.probe(path, env, msg, 60, "commit-tree", workTree.trim(), "-p", head, "-p", savedIndex.trim())
	if !commit.ok() {
		return zero, commit.err()
	}
	base := archivePrefix + refSafe(name)
	for i := 0; i < 50; i++ {
		ref := base
		if i > 0 {
			ref += "--" + now.Format("20060102T150405")
		}
		if i > 1 {
			ref += "-" + strconv.Itoa(i)
		}
		if r.git(r.Root, "update-ref", "-m", "hermes worktree archive", ref, commit.trim(), "").ok() {
			return Archive{ref, strings.TrimPrefix(ref, archivePrefix), commit.trim(), float64(now.Unix()), meta, digest(index.stdout)}, nil
		}
	}
	return zero, fmt.Errorf("could not create an archive ref for %s", name)
}

type blobEntry struct{ mode, hash, path string }

func (r *Repo) regularFiles(path string, env map[string]string) ([]blobEntry, error) {
	res := r.probe(path, env, nil, 60, "ls-files", "-s", "-z")
	if !res.ok() {
		return nil, res.err()
	}
	var files []blobEntry
	for _, line := range strings.Split(res.stdout, "\x00") {
		meta, rel, ok := strings.Cut(line, "\t")
		parts := strings.Fields(meta)
		if !ok || len(parts) != 3 || !(parts[0] == "100644" || parts[0] == "100755") {
			continue
		}
		if !filepath.IsLocal(rel) || !oid.MatchString(parts[1]) {
			return nil, fmt.Errorf("invalid archive path or blob")
		}
		files = append(files, blobEntry{parts[0], parts[1], rel})
	}
	return files, nil
}
func (r *Repo) rehashRaw(path string, env map[string]string) error {
	files, err := r.regularFiles(path, env)
	if err != nil {
		return err
	}
	var batch []string
	hashes := map[string]string{}
	for _, e := range files {
		file := filepath.Join(path, e.path)
		info, err := os.Lstat(file)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("file changed while archiving: %s", e.path)
		}
		if strings.Contains(e.path, "\n") || strings.HasPrefix(e.path, "\"") {
			raw, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			res := r.probe(path, env, raw, 300, "hash-object", "-w", "--no-filters", "--stdin")
			if !res.ok() {
				return res.err()
			}
			hashes[e.path] = res.trim()
		} else {
			batch = append(batch, e.path)
		}
	}
	if len(batch) > 0 {
		res := r.probe(path, env, []byte(strings.Join(batch, "\n")+"\n"), 300, "hash-object", "-w", "--no-filters", "--stdin-paths")
		if !res.ok() {
			return res.err()
		}
		ids := strings.Fields(res.stdout)
		if len(ids) != len(batch) {
			return fmt.Errorf("not every file was archived")
		}
		for i, id := range ids {
			hashes[batch[i]] = id
		}
	}
	var info bytes.Buffer
	for _, f := range files {
		if sha := hashes[f.path]; sha != "" {
			if !oid.MatchString(sha) {
				return fmt.Errorf("invalid archived blob")
			}
			fmt.Fprintf(&info, "%s %s\t%s\x00", f.mode, sha, f.path)
		}
	}
	if info.Len() == 0 {
		return nil
	}
	return r.probe(path, env, info.Bytes(), 300, "update-index", "-z", "--index-info").err()
}

// checkout-index still applies info/attributes. Restore the original bytes,
// including mixed line endings, using a rooted write for each regular file.
func (r *Repo) writeRaw(dest string, env map[string]string) error {
	files, err := r.regularFiles(dest, env)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, f := range files {
		res := r.probe(dest, env, nil, 300, "cat-file", "blob", f.hash)
		if !res.ok() {
			return res.err()
		}
		if st, err := root.Lstat(f.path); err == nil && st.Mode()&os.ModeSymlink != 0 {
			if err := root.Remove(f.path); err != nil {
				return err
			}
		}
		if err := root.MkdirAll(filepath.Dir(f.path), 0755); err != nil {
			return err
		}
		mode := os.FileMode(0644)
		if f.mode == "100755" {
			mode = 0755
		}
		if err := root.WriteFile(f.path, []byte(res.stdout), mode); err != nil {
			return err
		}
	}
	return nil
}

func (r *Repo) Restore(name, target string) (Restoration, error) {
	var result Restoration
	arc, err := r.findArchive(name)
	if err != nil {
		return result, err
	}
	head, index := arc.Text("head"), arc.Text("index_commit")
	parent := r.out(r.Root, "rev-parse", "--verify", arc.SHA+"^1")
	staged := r.out(r.Root, "rev-parse", "--verify", arc.SHA+"^2")
	if head == "" {
		head = parent
	}
	if index == "" {
		index = staged
	}
	if !oid.MatchString(head) || head != parent || !oid.MatchString(index) || index != staged {
		return result, fmt.Errorf("invalid archive parents for %s", arc.Ref)
	}
	if target == "" {
		target = arc.Text("path")
		if target == "" {
			target = filepath.Join(r.managed(), arc.Name)
		}
		if filepath.Dir(real(target)) != real(r.managed()) || symlink(r.managed()) {
			return result, fmt.Errorf("archive target outside .worktrees; pass an explicit --path")
		}
	}
	dest, err := filepath.Abs(target)
	if err != nil {
		return result, err
	}
	if entries, e := os.ReadDir(dest); !os.IsNotExist(e) && (e != nil || len(entries) > 0 || symlink(dest)) {
		return result, fmt.Errorf("%s already exists; pass a different path", dest)
	}
	branch := arc.Text("branch")
	detached := true
	args := []string{"worktree", "add", "--no-checkout"}
	if branch != "" && !strings.HasPrefix(branch, "-") && r.git(r.Root, "check-ref-format", "refs/heads/"+branch).ok() {
		tip := r.out(r.Root, "rev-parse", "--verify", "-q", "refs/heads/"+branch+"^{commit}")
		regs, known := r.registrations()
		active := false
		for _, reg := range regs {
			if reg.branch == branch {
				active = true
			}
		}
		if tip == "" {
			args = append(args, "-b", branch, dest, head)
			detached = false
		} else if known && tip == head && !active {
			args = append(args, dest, branch)
			detached = false
		}
	}
	if detached {
		args = append(args, "--detach", dest, head)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return result, err
	}
	if add := r.run(r.Root, nil, nil, 60, args...); !add.ok() {
		return result, add.err()
	}
	if err := r.restoreFiles(dest, arc, index); err != nil {
		return result, err
	}
	r.record()
	return Restoration{arc.Ref, dest, head, branch, detached, arc.Skipped()}, nil
}
func (r *Repo) restoreFiles(dest string, arc Archive, index string) error {
	env := r.archiveEnv(dest)
	if env == nil {
		return fmt.Errorf("could not verify Git filter configuration")
	}
	if res := r.probe(dest, env, nil, 60, "read-tree", arc.SHA+"^{tree}"); !res.ok() {
		return res.err()
	}
	if res := r.rawAttrs(dest, env, nil, "checkout-index", "-a", "-f"); !res.ok() {
		return res.err()
	}
	if err := r.writeRaw(dest, env); err != nil {
		return err
	}
	if res := r.probe(dest, env, nil, 60, "read-tree", index+"^{tree}"); !res.ok() {
		return res.err()
	}
	r.probe(dest, env, nil, 60, "update-index", "-q", "--refresh")
	return nil
}

func (r *Repo) record() {
	path := filepath.Join(r.Home, "worktree_repos.json")
	if os.MkdirAll(r.Home, 0700) != nil || symlink(path) || symlink(path+".lock") {
		return
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return
	}
	defer lock.Close()
	until := time.Now().Add(5 * time.Second)
	for syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		if time.Now().After(until) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	var registry struct {
		Version int      `json:"version"`
		Repos   []string `json:"repos"`
	}
	raw, _ := os.ReadFile(path)
	_ = json.Unmarshal(raw, &registry)
	registry.Version = 1
	seen := map[string]bool{}
	kept := []string{}
	for _, dir := range append(registry.Repos, real(r.Root)) {
		if dir != "" && !seen[dir] && exists(filepath.Join(dir, ".git")) {
			seen[dir] = true
			kept = append(kept, dir)
		}
	}
	registry.Repos = kept
	tmp, err := os.CreateTemp(r.Home, ".worktree-repos-")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(registry)
	if closeErr := tmp.Close(); err == nil && closeErr == nil {
		_ = os.Rename(tmp.Name(), path)
	}
}
