package plugins

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Official clone timeout constants / hint (plugins_cmd.py).
const (
	DefaultCloneTimeoutSeconds = 300
	MaxCloneTimeoutSeconds     = 3600
	CloneTimeoutHint           = "On a slow connection, raise plugins.clone_timeout_seconds in config.yaml."
)

var githubBrowserSegments = map[string]struct{}{
	"actions": {}, "blob": {}, "commit": {}, "commits": {}, "issues": {},
	"pull": {}, "pulls": {}, "releases": {}, "tree": {}, "wiki": {},
}

var urlSchemes = []string{"https://", "http://", "git@", "ssh://", "file://"}

// ResolveGitURL is official _resolve_git_url: cloneable URL + optional subdir.
// Pure string parsing — no network / no git / no clone.
func ResolveGitURL(identifier string) (gitURL string, subdir string, err error) {
	if hasURLScheme(identifier) {
		if strings.HasPrefix(identifier, "https://github.com/") {
			path := identifier[len("https://github.com/"):]
			path = strings.SplitN(path, "?", 2)[0]
			path = strings.SplitN(path, "#", 2)[0]
			path = strings.Trim(path, "/")
			parts := strings.Split(path, "/")
			if len(parts) >= 3 && parts[0] != "" && parts[1] != "" {
				if _, ok := githubBrowserSegments[parts[2]]; ok {
					repo := strings.TrimSuffix(parts[1], ".git")
					var sub string
					if parts[2] == "tree" && len(parts) >= 5 {
						sub = strings.Trim(strings.Join(filterEmpty(parts[4:]), "/"), "/")
					}
					return fmt.Sprintf("https://github.com/%s/%s.git", parts[0], repo), nullIfEmpty(sub), nil
				}
			}
		}
		if strings.Contains(identifier, "#") {
			gitURL, frag, _ := strings.Cut(identifier, "#")
			return gitURL, nullIfEmpty(strings.Trim(frag, "/")), nil
		}
		if i := strings.Index(identifier, ".git/"); i >= 0 {
			return identifier[:i] + ".git", nullIfEmpty(strings.Trim(identifier[i+len(".git/"):], "/")), nil
		}
		return identifier, "", nil
	}

	id, frag, _ := strings.Cut(identifier, "#")
	parts := filterEmpty(strings.Split(strings.Trim(id, "/"), "/"))
	if len(parts) >= 2 {
		var subParts []string
		subParts = append(subParts, parts[2:]...)
		subParts = append(subParts, filterEmpty(strings.Split(frag, "/"))...)
		sub := strings.Trim(strings.Join(subParts, "/"), "/")
		return fmt.Sprintf("https://github.com/%s/%s.git", parts[0], parts[1]), nullIfEmpty(sub), nil
	}
	return "", "", fmt.Errorf("Invalid plugin identifier: '%s'. "+
		"Use a Git URL or 'owner/repo' shorthand (optionally with a subdirectory: "+
		"'owner/repo/path/to/plugin').", identifier)
}

func hasURLScheme(s string) bool {
	for _, p := range urlSchemes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func filterEmpty(in []string) []string {
	var out []string
	for _, p := range in {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func nullIfEmpty(s string) string {
	return s
}

// SanitizePluginName is official _sanitize_plugin_name over a fixture pluginsDir.
// Returns the cleaned target path under pluginsDir, or an error with official
// ValueError typography. allowSubdir permits category keys like web/firecrawl.
// Path stay-inside check uses filepath.Clean (no symlink follow / no mkdir).
func SanitizePluginName(name, pluginsDir string, allowSubdir bool) (string, error) {
	if allowSubdir && name != "" {
		name = strings.Trim(name, "/")
	}
	if name == "" {
		return "", fmt.Errorf("Plugin name must not be empty.")
	}
	if name == "." || name == ".." {
		return "", fmt.Errorf("Invalid plugin name '%s': must not reference the plugins directory itself.", name)
	}
	bads := []string{"/", `\`, ".."}
	if allowSubdir {
		bads = []string{`\`, ".."}
	}
	for _, bad := range bads {
		if strings.Contains(name, bad) {
			return "", fmt.Errorf("Invalid plugin name '%s': must not contain '%s'.", name, bad)
		}
	}
	pluginsResolved := filepath.Clean(pluginsDir)
	target := filepath.Clean(filepath.Join(pluginsResolved, name))
	if target == pluginsResolved {
		return "", fmt.Errorf("Invalid plugin name '%s': resolves to the plugins directory itself.", name)
	}
	rel, err := filepath.Rel(pluginsResolved, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("Invalid plugin name '%s': resolves outside the plugins directory.", name)
	}
	return target, nil
}

// CloneFailureMessage is official _clone_failure_message body (plain text;
// callers that use Rich should escape gitError separately). No network.
func CloneFailureMessage(gitURL, gitError string) string {
	return fmt.Sprintf("Could not download the plugin from %s. Check the address (browse the catalog "+
		"with `hermes plugins search`), check your internet connection, or, if the repository "+
		"is private, sign in first with `gh auth login` (or set GITHUB_TOKEN in your .env).\n"+
		"Details: %s", gitURL, strings.TrimSpace(gitError))
}

// UnknownPluginMessage is official _unknown_plugin_message (Rich markup markers
// preserved). movedHint is optional official moved_plugin_hint text (empty =
// default list/install guidance). No home probe.
func UnknownPluginMessage(name string, downloadedOnly bool, movedHint string) string {
	if movedHint != "" {
		return fmt.Sprintf("[red]No plugin named '%s'.[/red] %s", name, movedHint)
	}
	scope := " Bundled plugins can only be enabled or disabled."
	if downloadedOnly {
		scope = " This command only works on downloaded plugins; bundled ones can only be enabled or disabled."
	}
	return fmt.Sprintf("[red]No plugin named '%s'.[/red] Run `hermes plugins list` to see the exact names "+
		"(nested plugins use their full key, e.g. web/firecrawl).%s "+
		"To add one: `hermes plugins install <owner/repo>`.", name, scope)
}

// LeftCoreMovedInstallHint is a home-free stand-in for moved_plugin_hint when
// name matches a left-core plugin_key / legacy name / catalog plugin id.
// Official sentence probes home for install command; here we use the catalog
// plugin id only (no filesystem).
func LeftCoreMovedInstallHint(name string) string {
	plugin := LegacyPluginAlias(name)
	if plugin == "" {
		// also accept catalog plugin id directly
		for _, f := range leftCoreAliases {
			if name == f.plugin {
				plugin = f.plugin
				break
			}
		}
	}
	if plugin == "" {
		return ""
	}
	return fmt.Sprintf("Install the '%s' plugin with `hermes plugins install %s`.", plugin, plugin)
}

// ClampCloneTimeoutSeconds mirrors _clone_timeout_seconds bounds (no config read).
func ClampCloneTimeoutSeconds(raw int) int {
	if raw < 1 {
		return DefaultCloneTimeoutSeconds
	}
	if raw > MaxCloneTimeoutSeconds {
		return MaxCloneTimeoutSeconds
	}
	return raw
}
