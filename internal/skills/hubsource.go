package skills

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SkillMeta is official skills_hub_models.SkillMeta.
type SkillMeta struct {
	Name, Description, Source, Identifier, TrustLevel, Repo, Path string
	Tags                                                          []string
	Extra                                                         map[string]any
}

// SkillBundle is official SkillBundle.
type SkillBundle struct {
	Name, Source, Identifier, TrustLevel string
	Files                                map[string]string
	Metadata                             map[string]any
}

// SkillSource is the hub adapter surface.
type SkillSource interface {
	SourceID() string
	Search(query string, limit int) []SkillMeta
	Inspect(identifier string) *SkillMeta
	Fetch(identifier string) *SkillBundle
	CurrentRevision(identifier string) string
}

// OfficialSource is OptionalSkillSource (local optional-skills tree only).
type OfficialSource struct{}

func (OfficialSource) SourceID() string              { return "official" }
func (OfficialSource) CurrentRevision(string) string { return "" }
func (o OfficialSource) optionalRoot() string        { return OptionalSkillsDir() }

func (o OfficialSource) localSkillMDs() []string {
	root := o.optionalRoot()
	if !isDir(root) {
		return nil
	}
	var out []string
	for _, rel := range rglobAll(root) {
		if filepath.Base(rel) != "SKILL.md" || IsExcludedSkillPath(rel, root) {
			continue
		}
		out = append(out, filepath.Join(root, filepath.FromSlash(rel)))
	}
	sort.Slice(out, func(i, j int) bool { return pathPartsLess(out[i], out[j]) })
	return out
}

func (o OfficialSource) metaFor(md string) *SkillMeta {
	root, err := os.OpenRoot(o.optionalRoot())
	if err != nil {
		return nil
	}
	defer root.Close()
	relMD, err := filepath.Rel(o.optionalRoot(), md)
	if err != nil || !filepath.IsLocal(relMD) {
		return nil
	}
	st, err := root.Stat(relMD)
	if err != nil || !st.Mode().IsRegular() {
		return nil
	}
	b, err := root.ReadFile(relMD)
	if err != nil {
		return nil
	}
	content := string(b)
	if strings.HasPrefix(content, "\ufeff") {
		content = content[len("\ufeff"):]
	}
	fm, _ := ParseFrontmatter(content)
	parent := filepath.Dir(md)
	rel, err := filepath.Rel(o.optionalRoot(), parent)
	if err != nil {
		return nil
	}
	rel = filepath.ToSlash(rel)
	name, _ := fm["name"].(string)
	if name == "" {
		name = filepath.Base(parent)
	}
	desc, _ := fm["description"].(string)
	if runes := []rune(desc); len(runes) > 200 {
		desc = string(runes[:200])
	}
	metadata, _ := fm["metadata"].(map[string]any)
	hermes, _ := metadata["hermes"].(map[string]any)
	raw, _ := hermes["tags"].([]any)
	var tags []string
	for _, item := range raw {
		if tag, ok := item.(string); ok {
			tags = append(tags, tag)
		}
	}
	return &SkillMeta{
		Name: name, Description: desc, Source: "official", Tags: tags,
		Identifier: "official/" + rel, TrustLevel: "builtin",
		Repo: "NousResearch/hermes-agent", Path: "optional-skills/" + rel,
	}
}

func (o OfficialSource) Search(query string, limit int) []SkillMeta {
	q := strings.ToLower(query)
	var out []SkillMeta
	for _, md := range o.localSkillMDs() {
		m := o.metaFor(md)
		if m == nil {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(m.Name), q) &&
			!strings.Contains(strings.ToLower(m.Description), q) && !strings.Contains(strings.ToLower(strings.Join(m.Tags, " ")), q) {
			continue
		}
		out = append(out, *m)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

func (o OfficialSource) Inspect(identifier string) *SkillMeta {
	rel, err := NormalizeBundlePath(strings.TrimPrefix(identifier, "official/"), "optional skill", true)
	if err != nil {
		return nil
	}
	root := o.optionalRoot()
	if strings.Contains(rel, "/") || strings.HasPrefix(identifier, "official/") {
		md := filepath.Join(root, filepath.FromSlash(rel), "SKILL.md")
		if m := o.metaFor(md); m != nil {
			return m
		}
	}
	name := filepath.Base(rel)
	for _, p := range o.localSkillMDs() {
		if filepath.Base(filepath.Dir(p)) == name {
			return o.metaFor(p)
		}
	}
	return nil
}

func (o OfficialSource) Fetch(identifier string) *SkillBundle {
	m := o.Inspect(identifier)
	if m == nil {
		return nil
	}
	rel := strings.TrimPrefix(m.Identifier, "official/")
	dir := filepath.Join(o.optionalRoot(), filepath.FromSlash(rel))
	base, err := os.OpenRoot(o.optionalRoot())
	if err != nil {
		return nil
	}
	defer base.Close()
	skill, err := base.OpenRoot(rel)
	if err != nil {
		return nil
	}
	defer skill.Close()
	files := map[string]string{}
	for _, r := range rglobAll(dir) {
		st, err := skill.Stat(r)
		if err != nil || !st.Mode().IsRegular() || isRuntimeCache(r, dir) {
			continue
		}
		b, err := skill.ReadFile(r)
		if err != nil {
			continue
		}
		files[r] = string(b)
	}
	if _, ok := files["SKILL.md"]; !ok {
		return nil
	}
	return &SkillBundle{
		Name: m.Name, Source: "official", Identifier: m.Identifier, TrustLevel: "builtin",
		Files: files, Metadata: map[string]any{},
	}
}

// DefaultSources is the hub router: official optional tree, URL, then GitHub (API later).
func DefaultSources() []SkillSource {
	return []SkillSource{OfficialSource{}, UrlSource{}, GitHubSource{}}
}

// SelectSources filters by source id.
func SelectSources(all []SkillSource, filter string) []SkillSource {
	if filter == "" || filter == "all" {
		return all
	}
	var out []SkillSource
	for _, s := range all {
		if s.SourceID() == filter {
			out = append(out, s)
		}
	}
	return out
}

var trustRank = map[string]int{"builtin": 3, "trusted": 2, "community": 1, "agent-created": 0}

// UnifiedSearch merges source results (official-first stable sort).
func UnifiedSearch(query string, sources []SkillSource, sourceFilter string, limit int) []SkillMeta {
	var all []SkillMeta
	for _, s := range SelectSources(sources, sourceFilter) {
		all = append(all, s.Search(query, 0)...)
	}
	seen := map[string]SkillMeta{}
	for _, r := range all {
		if prev, ok := seen[r.Identifier]; !ok || trustRank[r.TrustLevel] > trustRank[prev.TrustLevel] {
			seen[r.Identifier] = r
		}
	}
	out := make([]SkillMeta, 0, len(seen))
	for _, r := range seen {
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := trustRank[out[i].TrustLevel], trustRank[out[j].TrustLevel]
		if ri != rj {
			return ri > rj
		}
		if (out[i].Source == "official") != (out[j].Source == "official") {
			return out[i].Source == "official"
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// ResolveIdentifier is official _resolve_identifier.
func ResolveIdentifier(identifier string, sources []SkillSource) (string, *SkillMeta, *SkillBundle, SkillSource) {
	identifier = strings.TrimSpace(identifier)
	if identifier == "" {
		return "", nil, nil, nil
	}
	if !strings.Contains(identifier, "/") && !strings.HasPrefix(identifier, "http://") && !strings.HasPrefix(identifier, "https://") {
		hits := UnifiedSearch(identifier, sources, "all", 50)
		var exact []SkillMeta
		for _, h := range hits {
			if h.Name == identifier {
				exact = append(exact, h)
			}
		}
		if len(exact) == 0 {
			return "", nil, nil, nil
		}
		identifier = exact[0].Identifier
	}
	var firstMeta *SkillMeta
	var firstSrc SkillSource
	for _, s := range sources {
		meta := s.Inspect(identifier)
		bundle := s.Fetch(identifier)
		if bundle != nil {
			if meta == nil {
				meta = &SkillMeta{
					Name: bundle.Name, Source: bundle.Source, Identifier: bundle.Identifier,
					TrustLevel: bundle.TrustLevel, Description: frontmatterDesc(bundle.Files["SKILL.md"]),
				}
			}
			return identifier, meta, bundle, s
		}
		if firstMeta == nil && meta != nil {
			firstMeta, firstSrc = meta, s
		}
	}
	// Slash identifiers that look like github owner/repo/path: keep id for download-failure messaging.
	if firstSrc == nil {
		for _, s := range sources {
			if g, ok := s.(GitHubSource); ok && g.Claims(identifier) {
				return identifier, nil, nil, s
			}
		}
	}
	return identifier, firstMeta, nil, firstSrc
}
