package server

import (
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/gitprobe"
	"github.com/syntrofic/hermes-agent-go/internal/projects"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

type mergedProject struct {
	*projects.Node
	MergeKey string `json:"mergeKey"`
}

func projectDirectory(path string) string {
	if path == "" {
		return ""
	}
	if p, e := filepath.EvalSymlinks(path); e == nil {
		return filepath.Clean(p)
	}
	return filepath.Clean(path)
}

func dashboardProjectTree(scope dashboardScope, db *store.DB, limit, preview int) ([]*projects.Node, []string, error) {
	rows, e := db.ProjectSessions(limit, scope.Name)
	if e != nil {
		return nil, nil, e
	}
	declared, e := projects.DashboardList(scope.Home)
	if e != nil {
		return nil, nil, e
	}
	var paths []string
	for _, row := range rows {
		if cwd, ok := row["cwd"].(string); ok {
			paths = append(paths, cwd)
		}
	}
	for _, p := range declared {
		for _, f := range p.Folders {
			paths = append(paths, f.Path)
		}
	}
	gitprobe.Warm(paths)
	user, _ := os.UserHomeDir()
	user = projectDirectory(user)
	root := projectDirectory(scope.Home)
	builder := projects.TreeBuilder{
		PreviewLimit: preview, Resolve: gitprobe.Resolve,
		Exists: func(path string) bool { st, e := os.Stat(path); return e == nil && st.IsDir() },
		Junk: func(path string, repo bool) bool {
			p := projectDirectory(path)
			switch p {
			case "", "/", "/home", "/Users", root, user, filepath.Dir(user):
				return true
			}
			return repo && strings.HasPrefix(p, root+string(filepath.Separator))
		},
	}
	nodes, ids := builder.Build(declared, rows, nil)
	return nodes, ids, nil
}

func mergeProjectRows(dst, src *projects.Node, limit int) {
	repos := map[string]*projects.Repository{}
	for _, repo := range dst.Repos {
		repos[repo.ID] = repo
	}
	for _, repo := range src.Repos {
		prev := repos[repo.ID]
		if prev == nil {
			dst.Repos = append(dst.Repos, repo)
			repos[repo.ID] = repo
			continue
		}
		byID := map[string]*projects.Group{}
		for _, g := range prev.Groups {
			byID[g.ID] = g
		}
		for _, g := range repo.Groups {
			if old := byID[g.ID]; old != nil {
				old.Sessions = append(old.Sessions, g.Sessions...)
			} else {
				prev.Groups = append(prev.Groups, g)
				byID[g.ID] = g
			}
		}
		prev.Count += repo.Count
	}
	dst.Active = max(dst.Active, src.Active)
	dst.Count += src.Count
	dst.Tokens += src.Tokens
	dst.Cost += src.Cost
	dst.Previews = append(dst.Previews, src.Previews...)
	sort.SliceStable(dst.Previews, func(i, j int) bool {
		return profileRecency(dst.Previews[i], true) > profileRecency(dst.Previews[j], true)
	})
	dst.Previews = dst.Previews[:min(limit, len(dst.Previews))]
}

func (s *Server) handleProfileProjectTree(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	preview, ok := profileQueryInt(w, r, "preview_limit", 3)
	if !ok {
		return
	}
	limit, ok := profileQueryInt(w, r, "session_limit", 2000)
	if !ok {
		return
	}
	if preview < 0 {
		writeJSON(w, 422, fastapiGE("preview_limit", preview, 0))
		return
	}
	if limit < 0 {
		writeJSON(w, 422, fastapiGE("session_limit", limit, 0))
		return
	}
	scopes, code, problem := dashboardTargets(r.URL.Query().Get("profile"))
	if code != 0 {
		writeJSON(w, code, problem)
		return
	}
	nodes := []*mergedProject{}
	merged := map[string]*mergedProject{}
	ids := []string{}
	problems, _ := readProfileSessions(scopes, func(scope dashboardScope, db *store.DB) error {
		tree, scoped, e := dashboardProjectTree(scope, db, limit, preview)
		if e != nil {
			return e
		}
		ids = append(ids, scoped...)
		tag := func(rows sessionRows) {
			for _, row := range rows {
				row["profile"] = scope.Name
				row["is_default_profile"] = scope.Name == "default"
			}
		}
		for _, node := range tree {
			tag(node.Previews)
			for _, repo := range node.Repos {
				for _, g := range repo.Groups {
					tag(g.Sessions)
				}
			}
			path := node.ID
			if node.Path != nil && *node.Path != "" {
				path = *node.Path
			}
			key := projects.MergeKey(path)
			p := merged[key]
			if p == nil {
				p = &mergedProject{Node: node, MergeKey: key}
				merged[key] = p
				nodes = append(nodes, p)
				continue
			}
			if p.Auto && !node.Auto {
				p.Node, node = node, p.Node
			}
			mergeProjectRows(p.Node, node, preview)
		}
		return nil
	})
	sort.SliceStable(nodes, func(i, j int) bool { return nodes[i].Active > nodes[j].Active })
	writeJSON(w, 200, map[string]any{"projects": nodes, "active_id": nil, "scoped_session_ids": ids, "errors": problems})
}
