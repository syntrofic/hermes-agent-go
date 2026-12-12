package projects

import (
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/gitprobe"
)

const HomeID = "__no_project__"

type TreeBuilder struct {
	Resolve      func(string) gitprobe.Roots
	Junk         func(path string, repo bool) bool
	Exists       func(path string) bool
	PreviewLimit int
	Hydrate      bool
}
type SessionRows = []map[string]any
type TreeItem struct {
	ID    string  `json:"id"`
	Label string  `json:"label"`
	Path  *string `json:"path"`
}
type Group struct {
	TreeItem
	Main     bool        `json:"isMain"`
	Kanban   bool        `json:"isKanban"`
	Git      *bool       `json:"isGit,omitempty"`
	Sessions SessionRows `json:"sessions"`
}
type Repository struct {
	TreeItem
	Groups []*Group `json:"groups"`
	Count  int      `json:"sessionCount"`
}
type Node struct {
	TreeItem
	Color      *string       `json:"color"`
	Icon       *string       `json:"icon"`
	Auto       bool          `json:"isAuto"`
	Home       bool          `json:"isNoProject"`
	Count      int           `json:"sessionCount"`
	Active     float64       `json:"lastActive"`
	Tokens     int64         `json:"totalTokens"`
	Cost       float64       `json:"totalCostUsd"`
	Repos      []*Repository `json:"repos"`
	Previews   SessionRows   `json:"previewSessions"`
	SessionIDs []string      `json:"sessionIds"`
}

type Discovered struct {
	Root       string  `json:"root"`
	Label      string  `json:"label"`
	Sessions   int     `json:"sessions"`
	LastActive float64 `json:"last_active"`
}

func number(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	case int:
		return float64(n)
	}
	return 0
}
func activity(s map[string]any) float64 {
	if x := number(s["last_active"]); x != 0 {
		return x
	}
	return number(s["started_at"])
}
func recent(rows SessionRows) {
	sort.SliceStable(rows, func(i, j int) bool { return activity(rows[i]) > activity(rows[j]) })
}

func disambiguate(items []*TreeItem) {
	byLabel := map[string][]*TreeItem{}
	for _, item := range items {
		if item.Path != nil && *item.Path != "" {
			byLabel[item.Label] = append(byLabel[item.Label], item)
		}
	}
	for _, same := range byLabel {
		if len(same) < 2 {
			continue
		}
		maxDepth := 0
		paths := make([][]string, len(same))
		for i, item := range same {
			paths[i] = segments(*item.Path)
			maxDepth = max(maxDepth, len(paths[i])-1)
		}
		for depth := 1; depth <= maxDepth; depth++ {
			seen := map[string]bool{}
			for i, item := range same {
				parts := paths[i]
				item.Label = strings.Join(parts[max(0, len(parts)-1-depth):], "/")
				if item.Label == "" {
					item.Label = *item.Path
				}
				seen[item.Label] = true
			}
			if len(seen) == len(same) {
				break
			}
		}
	}
}

func newRepository(root, label string) *Repository {
	if label == "" {
		label = base(root)
	}
	if label == "" {
		label = root
	}
	return &Repository{TreeItem: TreeItem{root, label, &root}, Groups: []*Group{}}
}
func isTrunk(g *Group) bool {
	if !g.Main {
		return false
	}
	switch strings.ToLower(g.Label) {
	case "main", "master", "trunk", "develop":
		return true
	}
	return false
}
func groupLess(a, b *Group) bool {
	if isTrunk(a) != isTrunk(b) {
		return isTrunk(a)
	}
	if a.Kanban != b.Kanban {
		return !a.Kanban
	}
	x, y := activity(a.Sessions[0]), activity(b.Sessions[0])
	if x != y {
		return x > y
	}
	return strings.ToLower(a.Label) < strings.ToLower(b.Label)
}

func (b TreeBuilder) repositories(rows SessionRows, folders []Folder) []*Repository {
	out := []*Repository{}
	repos := map[string]*Repository{}
	groups := map[string]*Group{}
	for _, s := range rows {
		p := b.place(s)
		if p.id == "" {
			continue
		}
		id := groupKey(p.id)
		key := pathKey(p.repo)
		repo := repos[key]
		if repo == nil {
			repo = newRepository(p.repo, "")
			repos[key] = repo
			out = append(out, repo)
		}
		g := groups[id]
		if g == nil {
			g = &Group{TreeItem: TreeItem{p.id, p.label, &p.path}, Main: p.main, Kanban: p.kanban, Git: &p.git}
			groups[id] = g
			repo.Groups = append(repo.Groups, g)
		}
		g.Sessions = append(g.Sessions, s)
		repo.Count++
	}
	var labels []*TreeItem
	for _, repo := range out {
		var items []*TreeItem
		for _, g := range repo.Groups {
			recent(g.Sessions)
		}
		sort.SliceStable(repo.Groups, func(i, j int) bool { return groupLess(repo.Groups[i], repo.Groups[j]) })
		for _, g := range repo.Groups {
			items = append(items, &g.TreeItem)
			if !b.Hydrate {
				g.Sessions = SessionRows{}
			}
		}
		disambiguate(items)
		labels = append(labels, &repo.TreeItem)
	}
	disambiguate(labels)
	for _, f := range folders {
		raw := strings.TrimSpace(f.Path)
		root := b.resolve(raw).Repo
		if root == "" {
			root = strings.TrimRight(raw, "/\\")
		}
		key := pathKey(root)
		if key == "" || repos[key] != nil {
			continue
		}
		repo := newRepository(root, "")
		repos[key] = repo
		labels = append(labels, &repo.TreeItem)
		out = append(out, repo)
	}
	if len(folders) > 0 {
		disambiguate(labels)
	}
	return out
}

func (b TreeBuilder) node(item TreeItem, repos []*Repository, rows SessionRows) *Node {
	n := &Node{TreeItem: item, Repos: repos, Count: len(rows), Previews: SessionRows{}, SessionIDs: []string{}}
	for _, s := range rows {
		if id := field(s, "id"); id != "" {
			n.SessionIDs = append(n.SessionIDs, id)
		}
		n.Active = max(n.Active, activity(s))
		n.Tokens += int64(number(s["input_tokens"])) + int64(number(s["output_tokens"]))
		cost := number(s["actual_cost_usd"])
		if cost == 0 {
			cost = number(s["estimated_cost_usd"])
		}
		n.Cost += cost
	}
	if b.PreviewLimit > 0 {
		n.Previews = append(n.Previews, rows...)
		recent(n.Previews)
		n.Previews = n.Previews[:min(b.PreviewLimit, len(rows))]
	}
	return n
}

type folderIndex map[string]string

func (idx folderIndex) match(paths ...string) string {
	owner, depth := "", 0
	for _, target := range paths {
		parts := segments(pathKey(target))
		for i := len(parts); i > depth; i-- {
			if id := idx[strings.Join(parts[:i], "/")]; id != "" {
				owner, depth = id, i
				break
			}
		}
	}
	return owner
}

// Build orders explicit projects first, then workspace and discovery groups.
// Home renders at the front but its IDs come last in scoped_session_ids.
func (b TreeBuilder) Build(projects []Project, sessions SessionRows, discovered []Discovered) ([]*Node, []string) {
	idx := folderIndex{}
	for _, p := range projects {
		if p.Archived {
			continue
		}
		for _, f := range p.Folders {
			if k := pathKey(f.Path); k != "" && idx[k] == "" {
				idx[k] = p.ID
			}
		}
	}
	junk := func(p string, repo bool) bool { return b.Junk != nil && b.Junk(p, repo) }
	exists := func(p string) bool { return b.Exists == nil || b.Exists(p) }
	byProject := map[string]SessionRows{}
	automatic := map[string]SessionRows{}
	roots := []string{}
	var homeless SessionRows
	for _, s := range sessions {
		cwd, root := field(s, "cwd"), b.sessionRoot(s)
		if owner := idx.match(cwd, root); owner != "" {
			byProject[owner] = append(byProject[owner], s)
			continue
		}
		if root != "" {
			if junk(root, true) || !exists(root) {
				root = ""
			}
		} else if cwd != "" && !junk(cwd, false) {
			if p := b.place(s); p.repo != "" && exists(p.repo) {
				root = p.repo
			}
		}
		key := pathKey(root)
		if key == "" {
			homeless = append(homeless, s)
			continue
		}
		if _, ok := automatic[key]; !ok {
			roots = append(roots, root)
		}
		automatic[key] = append(automatic[key], s)
	}
	nodes, ids := []*Node{}, []string{}
	for _, p := range projects {
		if p.Archived {
			continue
		}
		rows := byProject[p.ID]
		name := p.Name
		if name == "" {
			name = p.ID
		}
		n := b.node(TreeItem{p.ID, name, p.Primary}, b.repositories(rows, p.Folders), rows)
		n.Color, n.Icon = p.Color, p.Icon
		ids = append(ids, n.SessionIDs...)
		nodes = append(nodes, n)
	}
	seen := map[string]bool{}
	var labels []*TreeItem
	addAuto := func(n *Node) {
		n.Auto = true
		seen[pathKey(n.ID)] = true
		labels = append(labels, &n.TreeItem)
		nodes = append(nodes, n)
		ids = append(ids, n.SessionIDs...)
	}
	for _, root := range roots {
		key := pathKey(root)
		rows := automatic[key]
		rs := b.repositories(rows, nil)
		var matched *Repository
		for _, r := range rs {
			if pathKey(r.ID) == key {
				matched = r
				break
			}
		}
		if matched == nil {
			homeless = append(homeless, rows...)
			continue
		}
		n := b.node(TreeItem{root, base(root), &root}, rs, rows)
		n.Count = matched.Count
		addAuto(n)
	}
	for _, entry := range discovered {
		root := strings.TrimSpace(entry.Root)
		if root == "" {
			continue
		}
		if live := b.resolve(root).Repo; live != "" {
			root = live
		}
		if seen[pathKey(root)] || junk(root, true) || idx.match(root) != "" {
			continue
		}
		repo := newRepository(root, entry.Label)
		n := b.node(repo.TreeItem, []*Repository{repo}, nil)
		n.Active, n.Count = entry.LastActive, entry.Sessions
		addAuto(n)
	}
	disambiguate(labels)
	if len(homeless) > 0 {
		recent(homeless)
		item := TreeItem{HomeID, "Home", nil}
		group := &Group{TreeItem: item, Sessions: SessionRows{}}
		if b.Hydrate {
			group.Sessions = homeless
		}
		repo := &Repository{TreeItem: item, Count: len(homeless), Groups: []*Group{group}}
		n := b.node(item, []*Repository{repo}, homeless)
		n.Home = true
		ids = append(ids, n.SessionIDs...)
		nodes = append([]*Node{n}, nodes...)
	}
	return nodes, ids
}
