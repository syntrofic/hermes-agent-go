package projects

import (
	"regexp"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/gitprobe"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

var (
	windowsRoot    = regexp.MustCompile(`^[a-zA-Z]:[/\\]`)
	kanbanWorktree = regexp.MustCompile(`^(.*[/\\]\.worktrees)[/\\]t_[0-9a-f]+[/\\]?$`)
	namedWorktree  = regexp.MustCompile(`^(.+)-wt-(.+)$`)
)

func segments(path string) []string {
	return strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' })
}

func base(path string) string {
	parts := segments(path)
	if len(parts) == 0 {
		return ""
	}
	return parts[len(parts)-1]
}

// Keys compare normalized segments, while the wire paths preserve the
// spelling from the session, including macOS decomposed filenames.
func pathKey(path string) string {
	value := strings.TrimSpace(path)
	key := norm.NFC.String(strings.Join(segments(path), "/"))
	if windowsRoot.MatchString(value) || strings.HasPrefix(value, "\\") || strings.HasPrefix(value, "//") {
		key = cases.Fold().String(key)
	}
	return key
}

func groupKey(id string) string {
	for _, sep := range []string{"::branch::", "::kanban"} {
		if root, suffix, ok := strings.Cut(id, sep); ok {
			return pathKey(root) + sep + suffix
		}
	}
	return pathKey(id)
}
func replaceBase(path, name string) string {
	path = strings.TrimRight(path, "/\\")
	head := path[:strings.LastIndexAny(path, "/\\")+1]
	if name == "" {
		return strings.TrimRight(head, "/\\")
	}
	return head + name
}

type placement struct {
	repo, id, label, path string
	main, kanban, git     bool
}

func trunk(root, branch string) placement {
	if branch == "" {
		branch = "main"
	}
	return placement{root, root + "::branch::" + branch, branch, root, true, false, true}
}
func taskGroup(root, dir string) placement {
	return placement{root, root + "::kanban", "kanban", dir, false, true, true}
}
func (b TreeBuilder) resolve(path string) gitprobe.Roots {
	if path == "" || b.Resolve == nil {
		return gitprobe.Roots{}
	}
	return b.Resolve(path)
}

// A removed worktree may have been named after its surviving sibling.
// Bound the fallback search, including worktree subdirectories.
func (b TreeBuilder) sibling(path string) string {
	if b.Resolve == nil {
		return ""
	}
	remaining := 4
	for p := strings.TrimRight(path, "/\\"); p != "" && remaining > 0; p = replaceBase(p, "") {
		parts := strings.Split(base(p), "-")
		for i := len(parts) - 1; i > 0 && remaining > 0; i-- {
			remaining--
			if r := b.resolve(replaceBase(p, strings.Join(parts[:i], "-"))).Repo; r != "" {
				return strings.TrimSpace(r)
			}
		}
	}
	return ""
}

func field(row map[string]any, name string) string {
	s, _ := row[name].(string)
	return strings.TrimSpace(s)
}
func (b TreeBuilder) sessionRoot(row map[string]any) string {
	if root := b.resolve(field(row, "cwd")).Repo; root != "" {
		return root
	}
	return field(row, "git_repo_root")
}
func (b TreeBuilder) place(row map[string]any) placement {
	saved := field(row, "git_repo_root")
	path := field(row, "cwd")
	if path == "" {
		path = saved
	}
	if path == "" {
		return placement{}
	}
	branch := field(row, "git_branch")
	info := b.resolve(path)
	if info.Repo != "" && info.Worktree != "" {
		if pathKey(info.Worktree) == pathKey(info.Repo) {
			return trunk(info.Repo, branch)
		}
		if m := kanbanWorktree.FindStringSubmatch(info.Worktree); m != nil {
			return taskGroup(info.Repo, m[1])
		}
		label := base(info.Worktree)
		if label == "" {
			label = info.Worktree
		}
		return placement{info.Repo, info.Worktree, label, info.Worktree, false, false, true}
	}
	if saved != "" {
		if m := kanbanWorktree.FindStringSubmatch(path); m != nil {
			return taskGroup(saved, m[1])
		}
		return trunk(saved, branch)
	}
	if sibling := b.sibling(path); sibling != "" {
		return trunk(sibling, branch)
	}
	label := base(path)
	if label == "" {
		return placement{}
	}
	if m := kanbanWorktree.FindStringSubmatch(path); m != nil {
		return taskGroup(replaceBase(m[1], ""), m[1])
	}
	if m := namedWorktree.FindStringSubmatch(label); m != nil {
		return placement{replaceBase(path, m[1]), path, m[2], path, false, false, true}
	}
	return placement{path, path + "::branch::main", label, path, true, false, false}
}
