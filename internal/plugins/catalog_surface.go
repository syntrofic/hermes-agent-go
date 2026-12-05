package plugins

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// LooksLikeCatalogName is official looks_like_catalog_name: bare [a-z0-9_-]
// token — not a URL, owner/repo, or path.
func LooksLikeCatalogName(identifier string) bool {
	if identifier == "" || strings.ContainsAny(identifier, `/\`) {
		return false
	}
	for _, p := range urlSchemes {
		if strings.HasPrefix(identifier, p) {
			return false
		}
	}
	return catalogNameRE.MatchString(identifier)
}

// RemovedFromCatalogInstallBlock is official raise_if_removed typography
// (install blocked). reason/date optional. Read-only string — no install refuse path.
func RemovedFromCatalogInstallBlock(name, reason, date string) string {
	detail := reason
	if detail == "" {
		detail = "no reason recorded"
	}
	if date != "" {
		detail += " (removed " + date + ")"
	}
	return fmt.Sprintf("Plugin '%s' was removed from the Hermes plugin catalog and is blocked from installation: %s",
		name, detail)
}

// CatalogNameNotFoundMessage is official resolve_catalog_name failure typography
// (without Rich color tags / without exiting).
func CatalogNameNotFoundMessage(identifier string) string {
	return fmt.Sprintf("'%s' is not in the Hermes plugin catalog and is not a Git URL or "+
		"owner/repo shorthand. Browse entries with `hermes plugins search`.", identifier)
}

// RefuseIncompatibleHermesMessage is official refuse_incompatible_catalog_entry
// hermes-gate typography. updateCmd is injected (official recommended_update_command).
func RefuseIncompatibleHermesMessage(name, requiresSpec, runningVersion, updateCmd string) string {
	reason := fmt.Sprintf("%s needs Hermes %s; this is %s.", name, requiresSpec, runningVersion)
	if updateCmd == "" {
		updateCmd = "hermes update"
	}
	return fmt.Sprintf("%s Update Hermes (`%s`) and install again.", reason, updateCmd)
}

// Official surface labels for re-pin consent.
var surfaceLabels = map[string]string{
	"capabilities":        "host capabilities",
	"tools":               "tools",
	"hooks":               "hooks",
	"python_dependencies": "Python dependencies",
	"desktop":             "Desktop UI half",
	"requires_auth":       "your sign-in for",
	"oauth":               "your OAuth sign-in for",
}

var presenceSurfaces = map[string]struct{}{"desktop": {}}

// SurfaceAdded is official _added: presence surfaces only widen when old empty.
func SurfaceAdded(surface string, old, neu map[string]struct{}) []string {
	if _, ok := presenceSurfaces[surface]; ok {
		if len(old) > 0 {
			return nil
		}
		return sortedSet(neu)
	}
	var out []string
	for k := range neu {
		if _, ok := old[k]; !ok {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// SurfaceDelta is official surface_delta: {surface: [added...]} for widened surfaces.
func SurfaceDelta(old, neu map[string]map[string]struct{}) map[string][]string {
	delta := map[string][]string{}
	for k := range surfaceLabels {
		added := SurfaceAdded(k, old[k], neu[k])
		if len(added) > 0 {
			delta[k] = added
		}
	}
	return delta
}

// SurfaceDeltaLines is official surface_delta_lines.
func SurfaceDeltaLines(delta map[string][]string) []string {
	keys := make([]string, 0, len(delta))
	for k := range delta {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []string
	for _, k := range keys {
		out = append(out, fmt.Sprintf("%s: %s", surfaceLabels[k], strings.Join(delta[k], ", ")))
	}
	return out
}

// RepinConsentRequiredMessage is official RepinConsentRequired.__init__ text.
func RepinConsentRequiredMessage(name, sha string, delta map[string][]string) string {
	suffix := ""
	if sha != "" {
		short := sha
		if len(short) > 8 {
			short = short[:8]
		}
		suffix = " to " + short
	}
	return fmt.Sprintf("Updating '%s'%s adds %s. Confirm to continue.",
		name, suffix, strings.Join(SurfaceDeltaLines(delta), "; "))
}

// SkipPreserveName is official _skip_preserve.
func SkipPreserveName(name string) bool {
	switch name {
	case "__pycache__", ".git", ".hermes-catalog.json":
		return true
	}
	return strings.HasSuffix(name, ".pyc")
}

var codeFileExtensions = map[string]struct{}{
	".py": {}, ".js": {}, ".ts": {}, ".sh": {}, ".bash": {}, ".rb": {}, ".pl": {}, ".php": {},
}
var noGitRevisionExtensions = map[string]struct{}{
	".mjs": {}, ".cjs": {}, ".jsx": {}, ".tsx": {},
}
var noGitRevisionFiles = map[string]struct{}{
	"plugin.yaml": {}, "plugin.yml": {}, "plugin.json": {}, "mcp.json": {},
	"pyproject.toml": {}, "package.json": {}, "package-lock.json": {}, "uv.lock": {},
}
var noGitRevisionDirs = map[string]struct{}{
	"dashboard": {}, "desktop": {}, "skills": {}, "sidecar": {}, "node_modules": {},
}

// RevisionOwnedWithoutGit is official _revision_owned_without_git for a
// slash-separated relative path (posix). Pure path classify — no git.
func RevisionOwnedWithoutGit(relPOSIX string) bool {
	relPOSIX = strings.TrimPrefix(relPOSIX, "./")
	base := path.Base(relPOSIX)
	ext := strings.ToLower(path.Ext(base))
	if _, ok := codeFileExtensions[ext]; ok {
		return true
	}
	if _, ok := noGitRevisionExtensions[ext]; ok {
		return true
	}
	if _, ok := noGitRevisionFiles[relPOSIX]; ok {
		return true
	}
	if parts := strings.Split(relPOSIX, "/"); len(parts) > 0 {
		if _, ok := noGitRevisionDirs[parts[0]]; ok {
			return true
		}
	}
	return false
}

func sortedSet(in map[string]struct{}) []string {
	out := make([]string, 0, len(in))
	for k := range in {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// StringSet builds a set from strings.
func StringSet(items ...string) map[string]struct{} {
	out := map[string]struct{}{}
	for _, s := range items {
		out[s] = struct{}{}
	}
	return out
}
