package plugins

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var githubHTTPSRe = regexp.MustCompile(`^https://github\.com/(?P<owner>[^/\s]+)/(?P<repo>[^/\s#]+?)(?:\.git)?$`)

// SourceToRepoSubdir is official _source_to_repo_subdir: install-metadata
// source → (repo-or-url, subdir). Pure string parse — no git / no network.
func SourceToRepoSubdir(source string) (repo, subdir string) {
	source = strings.TrimSpace(source)
	if source == "" {
		return "", ""
	}
	base, frag, _ := strings.Cut(source, "#")
	subdir = strings.Trim(frag, "/")
	base = strings.TrimSpace(base)
	if m := githubHTTPSRe.FindStringSubmatch(base); m != nil {
		return m[1] + "/" + m[2], subdir
	}
	return base, subdir
}

// ResolvedPackPlugin is official ResolvedPackPlugin.
type ResolvedPackPlugin struct {
	Entry             PackPluginEntry
	Identifier        string
	ResolveError      string
	IndexCapabilities []string
}

// CatalogPackMatch is the minimal catalog surface resolve_pack_plugins needs
// for a bare name (fixture catalog — no live fetch).
type CatalogPackMatch struct {
	Name              string
	InstallIdentifier string
	Capabilities      []string // tools+hooks+middleware flattened like official
}

// ResolvePackPlugins is official resolve_pack_plugins against an optional
// fixture catalog map (name → match). Nil/missing catalog yields
// "plugin catalog unavailable" / "not found" per entry — never fetches.
func ResolvePackPlugins(pack *PluginPack, catalog map[string]CatalogPackMatch) []ResolvedPackPlugin {
	if pack == nil {
		return nil
	}
	var out []ResolvedPackPlugin
	for _, entry := range pack.Plugins {
		if id := entry.InstallIdentifier(); id != "" {
			out = append(out, ResolvedPackPlugin{Entry: entry, Identifier: id})
			continue
		}
		if catalog == nil {
			out = append(out, ResolvedPackPlugin{
				Entry: entry, ResolveError: "plugin catalog unavailable: fixture catalog not provided",
			})
			continue
		}
		match, ok := catalog[entry.Name]
		if !ok || entry.Name == "" {
			out = append(out, ResolvedPackPlugin{
				Entry: entry, ResolveError: "not found in the plugin catalog",
			})
			continue
		}
		out = append(out, ResolvedPackPlugin{
			Entry: entry, Identifier: match.InstallIdentifier,
			IndexCapabilities: append([]string(nil), match.Capabilities...),
		})
	}
	return out
}

// PackReviewHeader is the bold header line of render_pack_review (plain text).
func PackReviewHeader(pack *PluginPack) string {
	if pack == nil {
		return ""
	}
	header := pack.Name
	if pack.Version != "" {
		header += " v" + pack.Version
	}
	if pack.Author != "" {
		header += " — by " + pack.Author
	}
	return header
}

// PackReviewLines is official render_pack_review content as plain lines
// (no Rich / no console). Config seed values are shown with %q (Go quote);
// tests must not put secret-shaped keys in seeds (parse already refuses them).
func PackReviewLines(pack *PluginPack, resolved []ResolvedPackPlugin) []string {
	if pack == nil {
		return nil
	}
	var lines []string
	lines = append(lines, PackReviewHeader(pack))
	if pack.Description != "" {
		lines = append(lines, pack.Description)
	}
	for _, rp := range resolved {
		caps := "(shown at install)"
		if len(rp.IndexCapabilities) > 0 {
			caps = strings.Join(rp.IndexCapabilities, ", ")
		}
		source := rp.Identifier
		if source == "" {
			source = "unresolved: " + rp.ResolveError
		}
		ref := rp.Entry.Ref
		if len(ref) > 12 {
			ref = ref[:12]
		}
		lines = append(lines, fmt.Sprintf("%s | %s | %s | %s", rp.Entry.Display(), source, ref, caps))
	}
	if len(pack.Config) > 0 {
		lines = append(lines, "Config seeds (plugins.entries.<id>, non-secret):")
		// stable-ish: sort plugin ids
		ids := make([]string, 0, len(pack.Config))
		for id := range pack.Config {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, pluginID := range ids {
			seed := pack.Config[pluginID]
			keys := make([]string, 0, len(seed))
			for k := range seed {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, key := range keys {
				lines = append(lines, fmt.Sprintf("  %s.%s = %q", pluginID, key, fmt.Sprint(seed[key])))
			}
		}
	}
	if len(pack.Skills) > 0 {
		lines = append(lines, "Pack lists skills (NOT auto-installed yet): "+strings.Join(pack.Skills, ", "))
		lines = append(lines, "Install them manually, e.g. `hermes skills install <id>`.")
	}
	lines = append(lines, fmt.Sprintf(
		"Installing a pack runs third-party code × %d plugins. Each plugin's declared capabilities still "+
			"require individual consent after install — a pack never bulk-grants.", len(resolved)))
	return lines
}

// PackProvenanceExportEntry builds one exportable plugins[] row from fixture
// install-metadata fields (no home scan / no load_config).
func PackProvenanceExportEntry(pluginID, source, revision string) (entry map[string]any, warn string) {
	repo, subdir := SourceToRepoSubdir(source)
	if repo == "" || !exactSHARe.MatchString(revision) {
		return nil, fmt.Sprintf("%s: no Git provenance (local-only or pre-metadata "+
			"install) — listed as a comment, not installable from this pack.", pluginID)
	}
	entry = map[string]any{"repo": repo, "ref": strings.ToLower(revision)}
	if subdir != "" {
		entry["subdir"] = subdir
	}
	return entry, ""
}

// FormatPackExportWarnings is official export_pack warning comment preamble.
func FormatPackExportWarnings(warnings []string) string {
	if len(warnings) == 0 {
		return ""
	}
	var lines []string
	for _, w := range warnings {
		lines = append(lines, "# WARNING (not exported): "+w)
	}
	return strings.Join(lines, "\n") + "\n"
}
