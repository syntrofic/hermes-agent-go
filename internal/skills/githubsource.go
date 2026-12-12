package skills

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// githubAPIBase is https://api.github.com unless HERMES_GITHUB_API_BASE points at a
// loopback mock (tests). Trailing slash stripped. Paths are /repos/{owner}/{repo}/…
func githubAPIBase() string {
	b := strings.TrimSpace(os.Getenv("HERMES_GITHUB_API_BASE"))
	if b == "" {
		return "https://api.github.com"
	}
	return strings.TrimRight(b, "/")
}

func githubAuthToken() string {
	return githubTokenFrom(os.Getenv)
}

func githubTokenFrom(getenv func(string) string) string {
	tok := strings.TrimSpace(getenv("GITHUB_TOKEN"))
	if tok == "" {
		tok = strings.TrimSpace(getenv("GH_TOKEN"))
	}
	return tok
}

func githubAuthHeaders() http.Header { return (GitHubSource{}).authHeaders() }
func (g GitHubSource) authHeaders() http.Header {
	getenv := g.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	h := http.Header{}
	h.Set("Accept", "application/vnd.github.v3+json")
	if tok := githubTokenFrom(getenv); tok != "" {
		h.Set("Authorization", "token "+tok)
	}
	return h
}

// GitHubSource fetches skills via the GitHub Contents / Trees API (official skills_hub_github).
type GitHubSource struct {
	// Getenv pins credentials to the selected dashboard profile.
	Getenv    func(string) string
	treeCache map[string]*githubTree
}

type githubTree struct {
	branch  string
	sha     string
	entries []githubTreeEntry
}

type githubTreeEntry struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	Type string `json:"type"`
}

func (GitHubSource) SourceID() string               { return "github" }
func (GitHubSource) Search(string, int) []SkillMeta { return nil }

func (g GitHubSource) Claims(identifier string) bool {
	id := strings.TrimSpace(identifier)
	if id == "" || strings.HasPrefix(id, "http://") || strings.HasPrefix(id, "https://") {
		return false
	}
	if strings.HasPrefix(id, "official/") || strings.HasPrefix(id, "well-known:") {
		return false
	}
	_, _, ok := splitRepoID(id)
	return ok
}

func splitRepoID(identifier string) (repo, skillPath string, ok bool) {
	parts := strings.SplitN(strings.TrimSpace(identifier), "/", 3)
	if len(parts) < 3 || parts[0] == "official" {
		return "", "", false
	}
	for _, part := range parts[:2] {
		if part == "" || part == "." || part == ".." {
			return "", "", false
		}
		for _, r := range part {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_') {
				return "", "", false
			}
		}
	}
	if _, err := NormalizeBundlePath(parts[2], "GitHub skill", true); err != nil {
		return "", "", false
	}
	return parts[0] + "/" + parts[1], parts[2], true
}

func githubTrust(identifier string) string {
	repo, _, ok := splitRepoID(identifier)
	if !ok {
		parts := strings.Split(identifier, "/")
		if len(parts) >= 2 {
			repo = parts[0] + "/" + parts[1]
		}
	}
	trusted := map[string]bool{
		"openai/skills": true, "anthropics/skills": true, "huggingface/skills": true,
		"NVIDIA/skills": true, "wandb/skills": true, "qdrant/skills": true,
		"pinecone-io/skills": true, "makenotion/skills": true, "Airtable/skills": true,
		"Shopify/Shopify-AI-Toolkit": true,
	}
	if trusted[repo] {
		return "trusted"
	}
	return "community"
}

func (g *GitHubSource) ensure() {
	if g.treeCache == nil {
		g.treeCache = map[string]*githubTree{}
	}
}

func (g GitHubSource) CurrentRevision(identifier string) string {
	repo, _, ok := splitRepoID(identifier)
	if !ok {
		return ""
	}
	src := &g
	src.ensure()
	t := src.getRepoTree(repo)
	if t == nil {
		return ""
	}
	return t.sha
}

func (g GitHubSource) Inspect(identifier string) *SkillMeta {
	b := g.Fetch(identifier)
	if b == nil {
		return nil
	}
	repo, skillPath, _ := splitRepoID(identifier)
	return &SkillMeta{
		Name: b.Name, Description: frontmatterDesc(b.Files["SKILL.md"]),
		Source: "github", Identifier: b.Identifier, TrustLevel: b.TrustLevel,
		Repo: repo, Path: strings.TrimRight(skillPath, "/"),
	}
}

func (g GitHubSource) Fetch(identifier string) *SkillBundle {
	repo, skillPath, ok := splitRepoID(identifier)
	if !ok {
		return nil
	}
	skillDir := strings.TrimRight(skillPath, "/")
	src := &g
	src.ensure()
	tree := src.getRepoTree(repo)
	var pinned string
	if tree != nil {
		pinned = tree.sha
	}
	skillMDPath := skillDir + "/SKILL.md"
	if skillDir == "" {
		skillMDPath = "SKILL.md"
	}
	skillMD := src.fetchFileText(repo, skillMDPath, pinned)
	if skillMD == "" {
		return nil
	}
	files := map[string]string{"SKILL.md": skillMD}
	if tree != nil {
		prefix := ""
		if skillDir != "" {
			prefix = skillDir + "/"
		}
		for _, e := range tree.entries {
			if e.Type != "blob" || e.Mode == "120000" {
				continue
			}
			if !strings.HasPrefix(e.Path, prefix) {
				continue
			}
			rel := strings.TrimPrefix(e.Path, prefix)
			if rel == "" || rel == "SKILL.md" {
				continue
			}
			base := rel
			if i := strings.LastIndex(rel, "/"); i >= 0 {
				base = rel[i+1:]
			}
			if strings.HasPrefix(base, ".") || strings.HasSuffix(base, ".pyc") || strings.Contains(rel, "__pycache__") {
				continue
			}
			if _, err := NormalizeBundlePath(rel, "bundle file path", true); err != nil {
				continue
			}
			text := src.fetchFileText(repo, e.Path, pinned)
			if text == "" {
				continue
			}
			files[rel] = text
		}
	}
	name := skillDir
	if i := strings.LastIndex(skillDir, "/"); i >= 0 {
		name = skillDir[i+1:]
	}
	if name == "" {
		name = strings.Split(repo, "/")[1]
	}
	url := "https://github.com/" + repo + "/" + skillPath
	if pinned != "" {
		url = fmt.Sprintf("https://github.com/%s/tree/%s", repo, pinned)
		if skillPath != "" {
			url += "/" + skillPath
		}
	}
	return &SkillBundle{
		Name: name, Source: "github", Identifier: identifier, TrustLevel: githubTrust(identifier),
		Files: files, Metadata: map[string]any{"source_url": url, "source_revision": pinned},
	}
}

func (g *GitHubSource) getRepoTree(repo string) *githubTree {
	if t, ok := g.treeCache[repo]; ok {
		return t
	}
	g.treeCache[repo] = nil
	repoData, err := g.githubGETJSON(githubAPIBase() + "/repos/" + repo)
	if err != nil || repoData == nil {
		return nil
	}
	branch, _ := repoData["default_branch"].(string)
	if branch == "" {
		branch = "main"
	}
	treeData, err := g.githubGETJSON(githubAPIBase() + "/repos/" + repo + "/git/trees/" + url.PathEscape(branch) + "?recursive=1")
	if err != nil || treeData == nil {
		return nil
	}
	if trunc, _ := treeData["truncated"].(bool); trunc {
		return nil
	}
	sha, _ := treeData["sha"].(string)
	rawTree, _ := treeData["tree"].([]any)
	var entries []githubTreeEntry
	for _, it := range rawTree {
		m, _ := it.(map[string]any)
		if m == nil {
			continue
		}
		entries = append(entries, githubTreeEntry{
			Path: fmt.Sprint(m["path"]),
			Mode: fmt.Sprint(m["mode"]),
			Type: fmt.Sprint(m["type"]),
		})
	}
	t := &githubTree{branch: branch, sha: sha, entries: entries}
	g.treeCache[repo] = t
	return t
}

func (g *GitHubSource) fetchFileText(repo, path, ref string) string {
	u := githubAPIBase() + "/repos/" + repo + "/contents/" + pathEscapeGitHub(path)
	if ref != "" {
		u += "?ref=" + url.QueryEscape(ref)
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return ""
	}
	h := g.authHeaders()
	h.Set("Accept", "application/vnd.github.v3.raw")
	req.Header = h
	cl := &http.Client{Timeout: 30 * time.Second, CheckRedirect: blockCrossOriginGitHub}
	resp, err := cl.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return ""
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return ""
	}
	text := string(b)
	if strings.HasPrefix(text, "\ufeff") {
		text = text[len("\ufeff"):]
	}
	return text
}

func pathEscapeGitHub(p string) string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

func (g *GitHubSource) githubGETJSON(rawURL string) (map[string]any, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header = g.authHeaders()
	cl := &http.Client{Timeout: 30 * time.Second, CheckRedirect: blockCrossOriginGitHub}
	resp, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	var out map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func blockCrossOriginGitHub(next *http.Request, via []*http.Request) error {
	if len(via) >= 10 || next.URL.Scheme != via[0].URL.Scheme || !strings.EqualFold(next.URL.Host, via[0].URL.Host) {
		return fmt.Errorf("unsafe GitHub API redirect")
	}
	return nil
}
