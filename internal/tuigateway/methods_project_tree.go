package tuigateway

import (
	"os"
	"path/filepath"

	"github.com/syntrofic/hermes-agent-go/internal/gitprobe"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/projects"
)

func init() {
	Register("projects.tree", projectHandler("tree"))
	Register("projects.project_sessions", projectHandler("project_sessions"))
}

func projectTreeRequest(dir string, s *projects.Store, op string, params map[string]any) (map[string]any, error) {
	hydrate := op == "project_sessions"
	id := strOrEmpty(params["project_id"])
	if hydrate && id == "" {
		return nil, projects.ArgumentError("project_id required")
	}
	db, err := sessionStoreForProjects(dir)
	if err != nil {
		if hydrate {
			return map[string]any{"project": nil}, nil
		}
		return map[string]any{"projects": []any{}, "active_id": nil, "scoped_session_ids": []string{}}, nil
	}
	defer db.Close()
	profile := StrParam(params, "profile", "")
	if dir == home.Dir() || profile == ".hermes" {
		profile = "default"
		if home.IsProfileShaped(dir) {
			profile = filepath.Base(dir)
		}
	}
	limit := intParam(params, "session_limit", 0)
	if limit == 0 {
		limit = 2000
		if hydrate {
			limit = 5000
		}
	}
	preview := intParam(params, "preview_limit", 0)
	if preview == 0 {
		preview = 3
	}
	if hydrate {
		preview = 0
	}
	rows, err := db.ProjectSessions(limit, profile)
	if err != nil {
		return nil, err
	}
	ps, err := s.List(false)
	if err != nil {
		return nil, err
	}
	active, err := s.ActiveID()
	if err != nil {
		return nil, err
	}
	var found []projects.Discovered
	if !hydrate {
		policy := loadRepoPolicy(dir)
		key := policy.key()
		if _, err = s.ReconcilePolicy(key, key == discoveryPolicy(nil).key()); err != nil {
			return nil, err
		}
		found, err = repoOverview(dir, db, s, policy.Enabled, false)
		if err != nil {
			return nil, err
		}
	}
	paths := make([]string, 0, len(rows))
	for _, r := range rows {
		paths = append(paths, strOrEmpty(r["cwd"]))
	}
	for _, p := range ps {
		for _, f := range p.Folders {
			paths = append(paths, f.Path)
		}
	}
	for _, r := range found {
		paths = append(paths, r.Root)
	}
	gitprobe.Warm(paths)
	known := map[string]bool{}
	builder := projects.TreeBuilder{
		PreviewLimit: preview, Hydrate: hydrate, Resolve: gitprobe.Resolve,
		Exists: func(path string) bool {
			if exists, ok := known[path]; ok {
				return exists
			}
			st, err := os.Stat(path)
			known[path] = err == nil && st.IsDir()
			return known[path]
		},
		Junk: func(path string, repo bool) bool { return junkProjectPath(path, dir, repo) },
	}
	nodes, scoped := builder.Build(ps, rows, found)
	if hydrate {
		for _, n := range nodes {
			if n.ID == id {
				return map[string]any{"project": n}, nil
			}
		}
		return map[string]any{"project": nil}, nil
	}
	return map[string]any{"projects": nodes, "active_id": projectActive(active), "scoped_session_ids": scoped}, nil
}
