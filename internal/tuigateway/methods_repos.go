package tuigateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf16"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/gitprobe"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/projects"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func init() {
	for _, op := range []string{"discover_repos", "record_repos"} {
		Register("projects."+op, projectHandler(op))
	}
}

type repoPolicy struct {
	Enabled bool     `json:"enabled"`
	Exclude []string `json:"exclude_paths"`
	Roots   []string `json:"roots"`
}

func discoveryPolicy(raw map[string]any) repoPolicy {
	get := func(key string) any {
		if v, ok := raw[key]; ok {
			return v
		}
		return raw["repo_scan_"+key]
	}
	paths := func(key string) []string {
		out := []string{}
		values, _ := get(key).([]any)
		for _, item := range values {
			if v := strings.TrimSpace(strOrEmpty(item)); v != "" {
				out = append(out, v)
			}
		}
		return out
	}
	enabled, ok := get("enabled").(bool)
	return repoPolicy{!ok || enabled, paths("exclude_paths"), paths("roots")}
}

func loadRepoPolicy(dir string) repoPolicy {
	cfg, err := config.Load(filepath.Join(dir, "config.yaml"))
	if err != nil || cfg == nil {
		cfg = config.Defaults()
	}
	return discoveryPolicy(mapSection(cfg, "desktop"))
}

// Match json.dumps(sort_keys=True, separators=(",",":")) in the shared
// project_meta table, including Python's ASCII escaping of non-ASCII paths.
func (p repoPolicy) key() string {
	paths := func(raw []string) []string {
		out := []string{}
		seen := map[string]bool{}
		user, _ := os.UserHomeDir()
		for _, v := range raw {
			if v == "~" {
				v = user
			} else if strings.HasPrefix(v, "~/") {
				v = filepath.Join(user, v[2:])
			}
			if !filepath.IsAbs(v) {
				v = filepath.Join(user, v)
			}
			v = filepath.Clean(v)
			if !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
		sort.Strings(out)
		return out
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(repoPolicy{p.Enabled, paths(p.Exclude), paths(p.Roots)})
	var ascii strings.Builder
	for _, r := range strings.TrimSpace(buf.String()) {
		if r < 127 {
			ascii.WriteRune(r)
			continue
		}
		for _, u := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&ascii, "\\u%04x", u)
		}
	}
	return ascii.String()
}

// walkRepos prunes nested checkouts and package caches. Missing volumes,
// walk errors and the result cap all make the scan non-authoritative.
func walkRepos(policy repoPolicy) ([]projects.Repo, bool) {
	repos := []projects.Repo{}
	seen := map[string]bool{}
	complete := true
	for _, root := range policy.Roots {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				complete = false
				return nil
			}
			if !entry.IsDir() {
				if path == root {
					complete = false
				}
				return nil
			}
			if path != root && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "node_modules") {
				return filepath.SkipDir
			}
			for _, exclude := range policy.Exclude {
				if path == exclude || strings.HasPrefix(path, strings.TrimRight(exclude, "/\\")+string(os.PathSeparator)) {
					return filepath.SkipDir
				}
			}
			if info, err := os.Stat(filepath.Join(path, ".git")); err == nil && info.IsDir() {
				if !seen[path] {
					seen[path] = true
					repos = append(repos, projects.Repo{Root: path, Label: filepath.Base(path)})
				}
				if len(repos) >= 500 {
					complete = false
					return filepath.SkipAll
				}
				return filepath.SkipDir
			} else if err != nil && !os.IsNotExist(err) {
				complete = false
			}
			return nil
		})
		if err != nil {
			complete = false
		}
		if len(repos) >= 500 {
			break
		}
	}
	return repos, complete
}

func canonicalProjectPath(raw string) string {
	path, _ := filepath.Abs(raw)
	// realpath also resolves symlinked ancestors of missing cache entries.
	tail := ""
	for {
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			return filepath.Join(resolved, tail)
		}
		next := filepath.Dir(path)
		if next == path {
			return filepath.Join(path, tail)
		}
		tail = filepath.Join(filepath.Base(path), tail)
		path = next
	}
}

func junkProjectPath(path, dir string, repo bool) bool {
	if path == "" {
		return true
	}
	real := canonicalProjectPath(path)
	user, _ := os.UserHomeDir()
	user = canonicalProjectPath(user)
	root := canonicalProjectPath(dir)
	switch real {
	case "/", user, filepath.Dir(user), "/home", "/Users", root:
		return true
	}
	return repo && strings.HasPrefix(real, root+string(filepath.Separator))
}

func sessionStoreForProjects(dir string) (*store.DB, error) {
	path := store.DefaultPath(dir)
	if dir != home.Dir() {
		return store.OpenReadOnly(path)
	}
	return store.Open(path)
}

func repoOverview(dir string, db *store.DB, s *projects.Store, includeCache, backfill bool) ([]projects.Discovered, error) {
	repos := []projects.Discovered{}
	index := map[string]int{}
	agg := func(root string) *projects.Discovered {
		i, ok := index[root]
		if !ok {
			i = len(repos)
			index[root] = i
			repos = append(repos, projects.Discovered{Root: root, Label: filepath.Base(root)})
		}
		return &repos[i]
	}
	if db != nil {
		rows, err := db.SQL.Query("SELECT cwd,COUNT(*),MAX(COALESCE(ended_at,started_at,0)) FROM sessions WHERE cwd IS NOT NULL AND TRIM(cwd)!='' AND archived=0 GROUP BY cwd")
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var paths []string
		stats := map[string]projects.Discovered{}
		for rows.Next() {
			var v projects.Discovered
			var cwd string
			if err = rows.Scan(&cwd, &v.Sessions, &v.LastActive); err != nil {
				return nil, err
			}
			paths = append(paths, cwd)
			stats[cwd] = v
		}
		if err = rows.Err(); err != nil {
			return nil, err
		}
		rows.Close()
		gitprobe.Warm(paths)
		roots := map[string]string{}
		for _, cwd := range paths {
			root := gitprobe.Resolve(cwd).Repo
			if root == "" {
				continue
			}
			roots[cwd] = root
			if junkProjectPath(root, dir, true) {
				continue
			}
			v := agg(root)
			v.Sessions += stats[cwd].Sessions
			v.LastActive = max(v.LastActive, stats[cwd].LastActive)
		}
		if len(roots) > 0 && backfill && !db.ReadOnly {
			_ = backfillRepoRoots(db, roots)
		}
	}
	if includeCache {
		cached, err := s.DiscoveredRepos()
		if err == nil {
			for _, entry := range cached {
				if junkProjectPath(entry.Root, dir, true) {
					continue
				}
				v := agg(entry.Root)
				if entry.Label != "" {
					v.Label = entry.Label
				}
			}
		}
	}
	sort.SliceStable(repos, func(i, j int) bool { return repos[i].LastActive > repos[j].LastActive })
	return repos, nil
}

func backfillRepoRoots(db *store.DB, roots map[string]string) error {
	tx, err := db.SQL.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for cwd, root := range roots {
		if _, err = tx.Exec("UPDATE sessions SET git_repo_root=? WHERE cwd=? AND COALESCE(git_repo_root,'')=''", root, cwd); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func repoRequest(dir string, s *projects.Store, op string, params map[string]any) (map[string]any, error) {
	policy := loadRepoPolicy(dir)
	key := policy.key()
	isDefault := key == discoveryPolicy(nil).key()
	if _, err := s.ReconcilePolicy(key, isDefault); err != nil {
		return nil, err
	}
	result := map[string]any{"discovery_policy": policy}
	if op == "record_repos" {
		accepted := isDefault
		if incoming, ok := params["discovery_policy"].(map[string]any); ok {
			accepted = discoveryPolicy(incoming).key() == key
		}
		accepted = policy.Enabled && accepted
		result["accepted"] = accepted
		if accepted || !policy.Enabled {
			inputs, _ := params["repos"].([]any)
			repos := []projects.Repo{}
			if accepted {
				for _, raw := range inputs {
					switch v := raw.(type) {
					case string:
						repos = append(repos, projects.Repo{Root: v})
					case map[string]any:
						if root := strOrEmpty(v["root"]); root != "" {
							repos = append(repos, projects.Repo{Root: root, Label: strOrEmpty(v["label"])})
						}
					}
				}
			}
			if _, err := s.RecordRepos(repos, true, &key); err != nil {
				return nil, err
			}
		}
	} else if PyTruthy(params["scan"]) && policy.Enabled {
		entries, complete := walkRepos(policy)
		if len(entries) > 0 {
			_, _ = s.RecordRepos(entries, complete, &key)
		}
	}
	db, _ := sessionStoreForProjects(dir)
	if db != nil {
		defer db.Close()
	}
	repos, err := repoOverview(dir, db, s, policy.Enabled, true)
	if err != nil {
		return nil, err
	}
	result["repos"] = repos
	return result, nil
}
