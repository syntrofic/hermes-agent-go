package worktree

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

var gitIdentity = regexp.MustCompile(`^(.*) <([^<>]*)> -?[0-9]+ [+-][0-9]{4}$`)

// Let Git resolve its normal identity without allowing global config to
// affect checkout, staging, commit signing, hooks or diff drivers.
func (v *Review) identity() error {
	probe := maps.Clone(v.env)
	for _, k := range []string{"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM"} {
		delete(probe, k)
		if val, ok := os.LookupEnv(k); ok {
			probe[k] = val
		}
	}
	for _, role := range []string{"GIT_AUTHOR", "GIT_COMMITTER"} {
		res := v.repo.probe(v.repo.Root, probe, nil, 5, "var", role+"_IDENT")
		if !res.ok() {
			return res.err()
		}
		m := gitIdentity.FindStringSubmatch(res.trim())
		if m == nil {
			return errors.New("git returned an invalid commit identity")
		}
		v.env[role+"_NAME"], v.env[role+"_EMAIL"] = m[1], m[2]
	}
	return nil
}

// List individual paths even below an untracked directory. A blanket add
// or discard must never silently include files hidden by the file policy.
func (v *Review) changedPaths(stagedOnly bool) ([]string, error) {
	args := []string{"status", "--porcelain=v1", "--no-renames", "-z", "--untracked-files=all"}
	if stagedOnly {
		args = append(args, "--untracked-files=no")
	}
	r := v.run(args...)
	if !r.ok() {
		return nil, r.err()
	}
	var paths []string
	for _, rec := range strings.Split(r.stdout, "\x00") {
		if rec == "" {
			continue
		}
		if len(rec) < 4 || rec[2] != ' ' {
			return nil, errors.New("invalid Git status record")
		}
		if stagedOnly && (rec[0] == ' ' || rec[0] == '?') {
			continue
		}
		p := rec[3:]
		if !filepath.IsLocal(p) || !v.pathOK(p) || strings.HasSuffix(p, "/") {
			return nil, errors.New("changes include a protected path")
		}
		paths = append(paths, ":(literal)"+p)
	}
	return paths, nil
}

func (v *Review) EditIndex(action, file string) error {
	var specs []string
	if file != "" {
		p, err := v.target(file)
		if err != nil {
			return err
		}
		specs = []string{":(literal)" + p}
	} else {
		var err error
		specs, err = v.changedPaths(action == "unstage")
		if err != nil || len(specs) == 0 {
			return err
		}
	}
	switch action {
	case "stage":
		return v.run(append([]string{"add", "-A", "--"}, specs...)...).err()
	case "unstage":
		return v.run(append([]string{"reset", "-q", "HEAD", "--"}, specs...)...).err()
	case "revert":
		if !v.run("rev-parse", "--verify", "HEAD").ok() {
			return errors.New("no committed revision to restore")
		}
		var tracked, newFiles []string
		for _, spec := range specs {
			check := v.run("ls-files", "-z", "--with-tree=HEAD", "--", spec)
			if !check.ok() {
				return check.err()
			}
			if check.stdout != "" {
				tracked = append(tracked, spec)
			} else {
				newFiles = append(newFiles, spec)
			}
		}
		if len(tracked) > 0 {
			restore := v.run(append([]string{"restore", "--source=HEAD", "--staged", "--worktree", "--"}, tracked...)...)
			if !restore.ok() {
				return restore.err()
			}
		}
		if len(newFiles) > 0 {
			return v.run(append([]string{"clean", "-f", "--"}, newFiles...)...).err()
		}
		return nil
	}
	return errors.New("invalid Git action")
}

func (v *Review) Commit(message string, push bool) error {
	if strings.TrimSpace(message) == "" {
		return errors.New("Commit message is required.")
	}
	if err := v.identity(); err != nil {
		return err
	}
	staged, err := v.changedPaths(true)
	if err != nil {
		return err
	}
	if len(staged) == 0 {
		if err = v.EditIndex("stage", ""); err != nil {
			return err
		}
	}
	if err = v.run("commit", "-m", message).err(); err != nil {
		return err
	}
	if push {
		return v.Push()
	}
	return nil
}

func (v *Review) Push() error {
	if v.line("rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}") != "" {
		return v.run("push").err()
	}
	if branch := v.line("rev-parse", "--abbrev-ref", "HEAD"); reviewRef(branch) && branch != "HEAD" {
		return v.run("push", "-u", "origin", branch).err()
	}
	return nil
}

func cleanBranch(name string) string {
	var b strings.Builder
	var last rune
	for _, c := range name {
		if unicode.IsSpace(c) {
			c = '-'
		}
		if !unicode.IsLetter(c) && !unicode.IsNumber(c) && !strings.ContainsRune("_./-", c) {
			continue
		}
		if c == last && strings.ContainsRune("-./", c) {
			continue
		}
		b.WriteRune(c)
		last = c
	}
	return strings.Trim(b.String(), "-./")
}
func (v *Review) Switch(branch string) (reviewObject, error) {
	target := cleanBranch(branch)
	if target == "" {
		return nil, errors.New("Branch name is required.")
	}
	if !v.run("check-ref-format", "--branch", target).ok() {
		return nil, fmt.Errorf("invalid branch %q", target)
	}
	if err := v.run("switch", target).err(); err != nil {
		return nil, err
	}
	return reviewObject{"branch": target}, nil
}
