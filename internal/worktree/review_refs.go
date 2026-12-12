package worktree

import "strings"

func (v *Review) Worktrees() []reviewObject {
	trees := []reviewObject{}
	// Use the NUL form to also preserve literal backslashes, whitespace and newlines.
	var current reviewObject
	for _, line := range strings.Split(v.out("worktree", "list", "--porcelain", "-z"), "\x00") {
		key, value, _ := strings.Cut(line, " ")
		if key == "worktree" {
			current = nil
			if v.pathOK(value) {
				current = reviewObject{"path": value, "branch": nil, "isMain": len(trees) == 0, "detached": false, "locked": false}
				trees = append(trees, current)
			}
		} else if current != nil {
			switch key {
			case "branch":
				current["branch"] = strings.TrimPrefix(value, "refs/heads/")
			case "detached", "locked":
				current[key] = true
			}
		}
	}
	return trees
}

func (v *Review) refs(refs ...string) []string {
	lines := v.out(append([]string{"for-each-ref", "--format=%(refname:short)", "--sort=-committerdate"}, refs...)...)
	if lines == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(lines, "\n"), "\n")
}
func (v *Review) pickerDefault(remote bool) string {
	if head := v.OriginHead(); head != "" {
		if remote {
			return head
		}
		return strings.TrimPrefix(head, "origin/")
	}
	if name := v.line("config", "--get", "init.defaultBranch"); name != "" {
		return name
	}
	for _, b := range []string{"main", "master"} {
		if v.run("show-ref", "--verify", "--quiet", "refs/heads/"+b).ok() {
			return b
		}
	}
	return ""
}
func (v *Review) Branches(base bool) []reviewObject {
	rows := []reviewObject{}
	trunk := v.pickerDefault(base)
	if base {
		for _, name := range v.refs("refs/heads", "refs/remotes") {
			rows = append(rows, reviewObject{"name": name, "isRemote": strings.HasPrefix(name, "origin/"), "isDefault": name == trunk})
		}
		return rows
	}
	locals := v.refs("refs/heads")
	if len(locals) == 0 {
		return rows
	}
	paths := map[any]any{}
	for _, row := range v.Worktrees() {
		paths[row["branch"]] = row["path"]
	}
	seen := map[string]bool{}
	for _, name := range locals {
		seen[name] = true
		rows = append(rows, reviewObject{"name": name, "isRemote": false, "isDefault": name == trunk, "checkedOut": paths[name] != nil, "worktreePath": paths[name]})
	}
	for _, name := range v.refs("refs/remotes") {
		_, short, _ := strings.Cut(name, "/")
		if strings.HasSuffix(name, "/HEAD") || seen[short] {
			continue
		}
		rows = append(rows, reviewObject{"name": name, "isRemote": true, "isDefault": false, "checkedOut": false, "worktreePath": nil})
	}
	return rows
}
