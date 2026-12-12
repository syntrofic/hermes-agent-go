package worktree

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var slugSeparators = regexp.MustCompile(`[^a-z0-9]+`)

func workSlug(s string) string {
	s = strings.Trim(slugSeparators.ReplaceAllString(strings.ToLower(s), "-"), "-")
	s = strings.TrimRight(s[:min(len(s), 40)], "-")
	if s == "" {
		return "work"
	}
	return s
}

func (v *Review) mainReview() (*Review, error) {
	line := v.run("worktree", "list", "--porcelain", "-z")
	if !line.ok() {
		return nil, line.err()
	}
	first, _, _ := strings.Cut(line.stdout, "\x00")
	main, ok := strings.CutPrefix(first, "worktree ")
	if !ok || !filepath.IsAbs(main) || !v.pathOK(main) {
		return nil, errors.New("main worktree is unavailable")
	}
	if main == v.repo.Root {
		return v, nil
	}
	return OpenReview(main, v.repo.Home, v.Allowed)
}

func (v *Review) ensureProject() error {
	if !v.pathOK(v.repo.Root) {
		return errors.New("repository outside workspace")
	}
	if v.line("rev-parse", "--is-inside-work-tree") != "true" {
		meta := filepath.Join(v.repo.Root, ".git")
		if _, err := os.Lstat(meta); !os.IsNotExist(err) {
			return errors.New("cannot verify the existing repository")
		}
		if err := v.run("init", "--template=").err(); err != nil {
			return err
		}
	}
	if v.run("rev-parse", "--verify", "HEAD").ok() {
		return nil
	}
	// Do not include a pre-existing index in an automatic root commit.
	return v.run("-c", "user.email=hermes@localhost", "-c", "user.name=Hermes", "commit", "--allow-empty", "--only", "-m", "Initial commit").err()
}
func (v *Review) fetchBranch(remote, branch string) bool {
	if !reviewRef(remote) || !reviewRef(branch) || !v.run("check-ref-format", "--branch", branch).ok() {
		return false
	}
	return v.run("fetch", remote, "+refs/heads/"+branch+":refs/remotes/"+remote+"/"+branch).ok()
}
func (v *Review) treeTarget(slug string) (string, error) {
	dir := filepath.Join(v.repo.Root, ".worktrees")
	if symlink(dir) || !v.pathOK(dir) {
		return "", errors.New("invalid worktree directory")
	}
	for n := 1; n <= 10000; n++ {
		target := filepath.Join(dir, slug)
		if n > 1 {
			target += fmt.Sprintf("-%d", n)
		}
		if _, err := os.Lstat(target); os.IsNotExist(err) && v.pathOK(target) {
			return target, nil
		} else if err != nil {
			return "", errors.New("worktree path unavailable")
		}
	}
	return "", errors.New("worktree name unavailable")
}
func (v *Review) AddTree(name, branch, base, existing string) (reviewObject, error) {
	requested := cleanBranch(existing)
	if existing != "" && requested == "" {
		return nil, errors.New("Branch name is required.")
	}
	if base != "" && !reviewRef(base) {
		return nil, errors.New("invalid base revision")
	}
	if err := v.ensureProject(); err != nil {
		return nil, err
	}
	main, err := v.mainReview()
	if err != nil {
		return nil, err
	}
	v = main
	root := v.repo.Root
	if name == "" {
		var buf [4]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return nil, err
		}
		name = fmt.Sprintf("work-%x", buf)
	}
	slug := workSlug(name)
	branch = cleanBranch(branch)
	if branch == "" {
		branch = "hermes/" + slug
	}
	var remote string
	var fetched bool
	if requested != "" {
		branch = requested
		if r, b, has := strings.Cut(requested, "/"); has && reviewRef(r) && reviewRef(b) {
			tracks := v.run("show-ref", "--verify", "--quiet", "refs/remotes/"+requested).ok()
			if !tracks && !v.run("show-ref", "--verify", "--quiet", "refs/heads/"+requested).ok() && v.run("remote", "get-url", r).ok() {
				fetched = v.fetchBranch(r, b)
			}
			if tracks || fetched {
				branch, remote = b, r
			}
		}
		if remote == "" && branch == v.pickerDefault(false) {
			if _, err = v.Switch(branch); err != nil {
				return nil, err
			}
			return reviewObject{"path": root, "branch": branch, "repoRoot": root}, nil
		}
		slug = workSlug(branch)
	}
	if !v.run("check-ref-format", "--branch", branch).ok() {
		return nil, errors.New("invalid branch name")
	}
	target, err := v.treeTarget(slug)
	if err != nil {
		return nil, err
	}
	switch {
	case remote != "":
		fetched = fetched || v.fetchBranch(remote, branch)
		if !v.run("worktree", "add", "--track", "-b", branch, target, requested).ok() {
			if err = v.run("worktree", "add", "-b", branch, target, requested).err(); err != nil {
				return nil, err
			}
			if fetched {
				v.run("remote", "set-branches", "--add", remote, branch)
				v.run("branch", "--set-upstream-to="+requested, branch)
			}
		}
	case requested != "":
		err = v.run("worktree", "add", target, branch).err()
	default:
		args := []string{"worktree", "add", "-b", branch, target}
		if b, remote := strings.CutPrefix(base, "origin/"); remote {
			v.fetchBranch("origin", b)
			args = append(args, "--no-track")
		}
		if base != "" {
			args = append(args, base)
		}
		r := v.run(args...)
		if !r.ok() && strings.Contains(strings.ToLower(r.stderr), "already exists") {
			r = v.run("worktree", "add", target, branch)
		}
		err = r.err()
	}
	if err != nil {
		return nil, err
	}
	v.repo.record()
	return reviewObject{"path": target, "branch": branch, "repoRoot": root}, nil
}
func (v *Review) RemoveTree(path string, force bool) (reviewObject, error) {
	if !filepath.IsAbs(path) || !v.pathOK(path) {
		return nil, errors.New("invalid worktree path")
	}
	main, err := v.mainReview()
	if err != nil {
		return nil, err
	}
	for _, t := range main.Worktrees() {
		if t["path"] == path && t["isMain"] == false && path != main.repo.Root {
			args := []string{"worktree", "remove"}
			if force {
				args = append(args, "--force")
			}
			if err = main.run(append(args, path)...).err(); err != nil {
				return nil, err
			}
			return reviewObject{"removed": path}, nil
		}
	}
	return nil, errors.New("expected a registered linked worktree")
}
