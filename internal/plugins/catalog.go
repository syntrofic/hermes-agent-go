package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/version"

	"gopkg.in/yaml.v3"
)

// Catalog tiers / categories match official plugin_catalog.py.
var (
	catalogNameRE  = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)
	catalogSHARe   = regexp.MustCompile(`^[0-9a-f]{40}$`)
	catalogVerRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,31}$`)
	defaultSpecClauseRE = regexp.MustCompile(`^\s*(>=|<=|==|!=|>|<)\s*\d+(\.\d+)*\s*$`)
	catalogTiers   = map[string]bool{"official": true, "verified": true, "community": true}
	catalogCats    = map[string]bool{
		"desktop": true, "memory": true, "platform": true, "web": true, "tools": true,
		"voice": true, "automation": true, "models": true, "general": true,
	}
	tierRank = map[string]int{"official": 0, "verified": 1, "community": 2}
)

// CatalogCaps is official CatalogCapabilities.
type CatalogCaps struct {
	ProvidesTools      []string `json:"provides_tools"`
	ProvidesHooks      []string `json:"provides_hooks"`
	ProvidesMiddleware []string `json:"provides_middleware"`
	RequiresEnv        []string `json:"requires_env"`
}

// CatalogEntry is official PluginCatalogEntry (fixture/in-tree subset).
type CatalogEntry struct {
	Name           string      `json:"name"`
	Repo           string      `json:"repo"`
	SHA            string      `json:"sha"`
	Description    string      `json:"description"`
	Maintainer     string      `json:"maintainer"`
	Tier           string      `json:"tier"`
	Category       string      `json:"category"`
	RequiresHermes string      `json:"requires_hermes"`
	Subdir         string      `json:"subdir"`
	DocsURL        string      `json:"docs_url"`
	Version        string      `json:"version"`
	Image          string      `json:"image"`
	Screenshots    []string    `json:"screenshots"`
	Readme         bool        `json:"readme"`
	Platforms      []string    `json:"platforms"`
	Title          string      `json:"title"`
	Onboarding     bool        `json:"onboarding"`
	Default        bool        `json:"default"`
	Capabilities   CatalogCaps `json:"capabilities"`
	KnownIssues    []string    `json:"known_issues"`
}

// LoadCatalog loads valid *.yaml entries from HERMES_PLUGIN_CATALOG (excludes
// removed.yaml). Never fetches the live catalog. Symlink dir/file escape refused.
// Unset/missing → empty.
func LoadCatalog() []CatalogEntry {
	dir := CatalogDir()
	if dir == "" {
		return nil
	}
	root := filepath.Clean(dir)
	st, err := os.Lstat(root)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return nil
	}
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []CatalogEntry
	for _, de := range ents {
		name := de.Name()
		if !strings.HasSuffix(name, ".yaml") || name == "removed.yaml" {
			continue
		}
		path := filepath.Join(root, name)
		st, err := os.Lstat(path)
		if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			continue
		}
		if !underDir(root, path) {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var raw map[string]any
		if err := yaml.Unmarshal(data, &raw); err != nil || raw == nil {
			continue
		}
		if e, ok := entryFromMapping(raw); ok {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func entryFromMapping(data map[string]any) (CatalogEntry, bool) {
	name := strings.TrimSpace(asString(data["name"]))
	repo := strings.TrimSpace(asString(data["repo"]))
	sha := strings.ToLower(strings.TrimSpace(asString(data["sha"])))
	tier := asString(data["tier"])
	if tier == "" {
		tier = "community"
	}
	category := asString(data["category"])
	if category == "" {
		category = "desktop"
	}
	if !catalogNameRE.MatchString(name) || !strings.HasPrefix(repo, "https://") ||
		!catalogSHARe.MatchString(sha) || !catalogTiers[tier] || !catalogCats[category] {
		return CatalogEntry{}, false
	}
	version := strings.TrimSpace(asString(data["version"]))
	if version != "" && !catalogVerRE.MatchString(version) {
		version = ""
	}
	capsRaw, _ := data["capabilities"].(map[string]any)
	if capsRaw == nil {
		capsRaw = map[string]any{}
	}
	readme := true
	if v, ok := data["readme"]; ok && v == false {
		readme = false
	}
	onboarding, _ := data["onboarding"].(bool)
	def := catalogDefaultHere(data["default"])
	if def && tier != "official" && tier != "verified" {
		def = false
	}
	return CatalogEntry{
		Name:           name,
		Repo:           repo,
		SHA:            sha,
		Description:    strings.TrimSpace(asString(data["description"])),
		Maintainer:     strings.TrimSpace(asString(data["maintainer"])),
		Tier:           tier,
		Category:       category,
		RequiresHermes: strings.TrimSpace(asString(data["requires_hermes"])),
		Subdir:         strings.TrimSpace(asString(data["subdir"])),
		DocsURL:        catalogDocsURL(asString(data["docs_url"])),
		Version:        version,
		Image:          catalogImageURL(asString(data["image"])),
		Screenshots:    catalogScreenshotURLs(data["screenshots"]),
		Readme:         readme,
		Platforms:      strListAny(data["platforms"]),
		Title:          strings.TrimSpace(asString(data["title"])),
		Onboarding:     onboarding,
		Default:        def,
		Capabilities: CatalogCaps{
			ProvidesTools:      strListAny(capsRaw["provides_tools"]),
			ProvidesHooks:      strListAny(capsRaw["provides_hooks"]),
			ProvidesMiddleware: strListAny(capsRaw["provides_middleware"]),
			RequiresEnv:        strListAny(capsRaw["requires_env"]),
		},
		KnownIssues: strListAny(data["known_issues"]),
	}, true
}


// catalogDefaultHere is official plugin_catalog._default_here: true, or a
// comma-AND of comparator clauses judged like requires_hermes (unknown running
// version passes via versionSatisfies). Invalid specs are not defaults.
func catalogDefaultHere(raw any) bool {
	switch v := raw.(type) {
	case bool:
		return v
	case string:
		spec := strings.TrimSpace(v)
		if spec == "" {
			return false
		}
		for _, clause := range strings.Split(spec, ",") {
			if !defaultSpecClauseRE.MatchString(clause) {
				return false
			}
		}
		return versionSatisfies(spec, version.Version)
	default:
		return false
	}
}

func strListAny(v any) []string {
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, e := range list {
		switch x := e.(type) {
		case string:
			if s := strings.TrimSpace(x); s != "" {
				out = append(out, s)
			}
		case int:
			out = append(out, strconv.Itoa(x))
		case int64:
			out = append(out, strconv.Itoa(int(x)))
		case float64:
			out = append(out, strconv.Itoa(int(x)))
		}
	}
	return out
}

// FilterCatalog is official filter_entries: case-insensitive substring over
// name, description, and declared tools; empty query = all.
func FilterCatalog(entries []CatalogEntry, query string) []CatalogEntry {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return entries
	}
	var out []CatalogEntry
	for _, e := range entries {
		if strings.Contains(strings.ToLower(e.Name), q) ||
			strings.Contains(strings.ToLower(e.Description), q) {
			out = append(out, e)
			continue
		}
		hit := false
		for _, t := range e.Capabilities.ProvidesTools {
			if strings.Contains(strings.ToLower(t), q) {
				hit = true
				break
			}
		}
		if hit {
			out = append(out, e)
		}
	}
	return out
}

// SortCatalogBrowse is official _render_entries order: category, tier rank, name.
func SortCatalogBrowse(entries []CatalogEntry) []CatalogEntry {
	out := append([]CatalogEntry(nil), entries...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Category != out[j].Category {
			return out[i].Category < out[j].Category
		}
		ri, rj := tierRank[out[i].Tier], tierRank[out[j].Tier]
		if ri != rj {
			return ri < rj
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// PinLabel is official pin_label.
func PinLabel(e CatalogEntry) string {
	sha8 := e.SHA
	if len(sha8) > 8 {
		sha8 = sha8[:8]
	}
	if e.Version != "" {
		return e.Version + " @ " + sha8
	}
	return sha8
}

// CapabilityCounts is official _capability_counts (plain text).
func CapabilityCounts(e CatalogEntry) string {
	caps := e.Capabilities
	var parts []string
	if n := len(caps.ProvidesTools); n == 1 {
		parts = append(parts, "1 tool")
	} else if n > 1 {
		parts = append(parts, strconv.Itoa(n)+" tools")
	}
	if n := len(caps.ProvidesHooks); n == 1 {
		parts = append(parts, "1 hook")
	} else if n > 1 {
		parts = append(parts, strconv.Itoa(n)+" hooks")
	}
	if n := len(caps.ProvidesMiddleware); n == 1 {
		parts = append(parts, "1 middleware")
	} else if n > 1 {
		parts = append(parts, strconv.Itoa(n)+" middleware")
	}
	if n := len(caps.RequiresEnv); n > 0 {
		parts = append(parts, strconv.Itoa(n)+" env")
	}
	if len(parts) == 0 {
		return "—"
	}
	return strings.Join(parts, ", ")
}


// EntryCapabilitySummary is official plugin_catalog.entry_capability_summary
// (read-only install/enable prompt paragraph; no network, no install).
func EntryCapabilitySummary(e CatalogEntry) string {
	caps := e.Capabilities
	var parts []string
	for _, row := range []struct {
		label string
		items []string
	}{
		{"registers tool(s):", caps.ProvidesTools},
		{"hook(s):", caps.ProvidesHooks},
		{"middleware:", caps.ProvidesMiddleware},
		{"requires env var(s):", caps.RequiresEnv},
	} {
		if len(row.items) == 0 {
			continue
		}
		parts = append(parts, row.label+" "+strings.Join(row.items, ", "))
	}
	bits := []string{fmt.Sprintf("%s (%s, maintained by %s)", e.Name, e.Tier, e.Maintainer)}
	if e.Description != "" {
		bits = append(bits, e.Description)
	}
	body := "declares no tools, hooks, middleware, or env vars"
	if len(parts) > 0 {
		body = strings.Join(parts, "; ")
	}
	bits = append(bits, "This plugin "+body+".")
	if len(e.Platforms) > 0 {
		bits = append(bits, "Platforms: "+strings.Join(e.Platforms, ", ")+".")
	}
	if strings.TrimSpace(e.RequiresHermes) != "" {
		bits = append(bits, "Requires Hermes "+strings.TrimSpace(e.RequiresHermes)+".")
	}
	if len(e.KnownIssues) > 0 {
		bits = append(bits, "Known issues: "+strings.Join(e.KnownIssues, "; ")+".")
	}
	return strings.Join(bits, " ")
}
