package plugins

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

// InstallOptions are the CLI flags of cmd_install (catalog pin / live catalog fetch
// for bare names stay for a follow-up; this path covers Git URL and owner/repo).
// CatalogInstallBlock is written into .install-metadata.json under "catalog".
type CatalogInstallBlock struct {
	Name string
	Repo string
	Tier string
	Pin  string
}

type InstallOptions struct {
	Force        bool
	Enable       *bool // nil = prompt (non-TTY → false)
	Ref          string
	AllowRemoved bool
	NoDeps       bool
	YesDeps      bool
	Brief        bool
	// Catalog, when set, records curated provenance on the install metadata + sidecar.
	Catalog *CatalogInstallBlock
}

// rewriteGitURLForTest, when non-nil, rewrites the clone URL (tests map https→file://).
var rewriteGitURLForTest func(string) string


// InstallResult is what cmd_install prints after a successful publish.
type InstallResult struct {
	Target        string
	InstalledName string
	Identifier    string
	GitURL        string
	Revision      string
	Enabled       bool
}

// InstallFromGit is official cmd_install + _install_plugin_core for Git URL / owner/repo
// and bare catalog names (resolved through LoadCatalogLive). Threat-scan / PM dependency
// admission are not ported here (D10).
func InstallFromGit(ctx context.Context, home, identifier string, opts InstallOptions) (InstallResult, error) {
	var out InstallResult
	out.Identifier = identifier
	if LooksLikeCatalogName(identifier) {
		entry := FindCatalogEntryForUser(home, identifier)
		if entry == nil {
			return out, fmt.Errorf("%s", CatalogNameNotFoundMessage(identifier))
		}
		return InstallCatalogEntry(ctx, home, *entry, opts)
	}
	return installFromGitResolved(ctx, home, identifier, opts)
}

func installFromGitResolved(ctx context.Context, home, identifier string, opts InstallOptions) (InstallResult, error) {
	var out InstallResult
	out.Identifier = identifier
	gitURL, subdir, err := ResolveGitURL(identifier)
	if err != nil {
		return out, err
	}
	out.GitURL = gitURL
	if !opts.AllowRemoved {
		for _, cand := range []string{identifier, gitURL} {
			if rem := MatchRemoved(cand, LoadRemovedEntries(home)); rem != nil {
				return out, fmt.Errorf("%s", RemovedFromCatalogInstallBlock(identifier, rem.Reason, rem.Date))
			}
		}
	}
	gitExe, err := exec.LookPath("git")
	if err != nil {
		return out, fmt.Errorf("git is not installed or not in PATH.")
	}
	pluginsDir := UserPluginsDir(home)
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		return out, err
	}
	tmp, err := os.MkdirTemp(pluginsDir, ".install-")
	if err != nil {
		return out, err
	}
	defer os.RemoveAll(tmp)
	tmpClone := filepath.Join(tmp, "plugin")
	cloneURL := gitURL
	if rewriteGitURLForTest != nil {
		cloneURL = rewriteGitURLForTest(gitURL)
	}
	rev, err := clonePluginRepo(ctx, gitExe, tmpClone, cloneURL, opts.Ref, subdir)
	if err != nil {
		return out, err
	}
	out.Revision = rev
	tmpTarget := tmpClone
	if subdir != "" {
		tmpTarget = filepath.Join(tmpClone, filepath.FromSlash(strings.Trim(subdir, "/")))
	}
	manifest := readPluginManifest(tmpTarget)
	pluginName := asString(manifest["name"])
	if pluginName == "" {
		if subdir != "" {
			pluginName = filepath.Base(filepath.Clean(subdir))
		} else {
			pluginName = RepoNameFromURL(gitURL)
		}
	}
	target, err := SanitizePluginName(pluginName, pluginsDir, false)
	if err != nil {
		return out, err
	}
	out.InstalledName = pluginName
	out.Target = target
	source := CanonicalSource(gitURL, subdir)
	meta := ReadInstallMetadata(home)
	if st, err := os.Stat(target); err == nil && st.IsDir() && !opts.Force {
		return out, fmt.Errorf("Plugin '%s' already exists. Use force reinstall or run `hermes plugins update %s`.", pluginName, pluginName)
	}
	if opts.Force {
		_ = os.RemoveAll(target)
	}
	if err := os.Rename(tmpTarget, target); err != nil {
		if err := copyDir(tmpTarget, target); err != nil {
			return out, err
		}
	}
	record := map[string]any{
		"pinned":   opts.Ref != "",
		"revision": rev,
		"source":   source,
	}
	if opts.AllowRemoved {
		record["allow_removed"] = true
	}
	if opts.Catalog != nil {
		pin := opts.Catalog.Pin
		if pin == "" {
			pin = rev
		}
		tier := opts.Catalog.Tier
		if tier == "" {
			tier = "community"
		}
		record["catalog"] = map[string]any{
			"name": opts.Catalog.Name,
			"repo": opts.Catalog.Repo,
			"tier": tier,
			"pin":  pin,
			"sha":  pin,
		}
	}
	meta[pluginName] = record
	if err := WriteInstallMetadata(home, meta); err != nil {
		return out, err
	}
	if opts.Catalog != nil {
		writeCatalogSidecar(target, *opts.Catalog, rev)
	}
	if opts.Enable != nil && *opts.Enable && !opts.NoDeps {
		if _, err := Activate(home, pluginName, true); err == nil {
			out.Enabled = true
		}
	}
	return out, nil
}

func clonePluginRepo(ctx context.Context, gitExe, dest, gitURL, revision, subdir string) (string, error) {
	parent := filepath.Dir(dest)
	args := []string{"clone", "--depth", "1"}
	if subdir != "" {
		args = append(args, "--filter=blob:none", "--no-checkout")
	} else if revision != "" {
		args = append(args, "--no-checkout")
	}
	args = append(args, gitURL, dest)
	env := proc.EnvList(proc.NoninteractiveGitEnv(nil))
	r := proc.Run(ctx, proc.Cmd{Argv: append([]string{gitExe}, args...), Env: env, Dir: parent, Timeout: 120 * time.Second})
	if r.ExitCode != 0 {
		detail := strings.TrimSpace(string(r.Stderr) + string(r.Stdout))
		return "", fmt.Errorf("Could not download the plugin from %s. Check the address (browse the catalog with `hermes plugins search`), check your internet connection, or, if the repository is private, sign in first with `gh auth login` (or set GITHUB_TOKEN in your .env).\nDetails: %s", gitURL, detail)
	}
	if revision != "" {
		r = proc.Run(ctx, proc.Cmd{Argv: []string{gitExe, "checkout", "--force", revision}, Env: env, Dir: dest, Timeout: 60 * time.Second})
		if r.ExitCode != 0 {
			return "", fmt.Errorf("Git checkout of %s failed: %s", revision, strings.TrimSpace(string(r.Stderr)))
		}
	} else if subdir != "" {
		r = proc.Run(ctx, proc.Cmd{Argv: []string{gitExe, "checkout", "HEAD"}, Env: env, Dir: dest, Timeout: 60 * time.Second})
		if r.ExitCode != 0 {
			return "", fmt.Errorf("Git checkout of the plugin subdirectory failed: %s", strings.TrimSpace(string(r.Stderr)))
		}
	}
	r = proc.Run(ctx, proc.Cmd{Argv: []string{gitExe, "rev-parse", "HEAD"}, Env: env, Dir: dest, Timeout: 15 * time.Second})
	if r.ExitCode != 0 {
		return "", fmt.Errorf("Could not determine installed Git revision")
	}
	return strings.TrimSpace(string(r.Stdout)), nil
}

func copyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, b, info.Mode().Perm())
	})
}

// FormatInstallPanel is official _display_after_install's default Panel (expand=False).
func FormatInstallPanel(identifier, pluginDir string) string {
	line1 := "Plugin installed: " + identifier
	line2 := "Location: " + pluginDir
	inner := utf8.RuneCountInString(line1)
	if n := utf8.RuneCountInString(line2); n > inner {
		inner = n
	}
	width := inner + 2 // one space pad each side inside the border
	title := " ✓ Installed "
	titleCells := utf8.RuneCountInString(title)
	if titleCells > width {
		width = titleCells
	}
	side := width - titleCells
	left, right := side/2, side-side/2
	var b strings.Builder
	b.WriteByte('\n')
	b.WriteString("╭")
	b.WriteString(strings.Repeat("─", left))
	b.WriteString(title)
	b.WriteString(strings.Repeat("─", right))
	b.WriteString("╮\n")
	pad := func(s string) string {
		padn := inner - utf8.RuneCountInString(s)
		if padn < 0 {
			padn = 0
		}
		return "│ " + s + strings.Repeat(" ", padn) + " │\n"
	}
	b.WriteString(pad(line1))
	b.WriteString(pad(line2))
	b.WriteString("╰")
	b.WriteString(strings.Repeat("─", width))
	b.WriteString("╯\n")
	b.WriteByte('\n')
	return b.String()
}

// NotEnabledNotice is official _not_enabled_notice for a non-provider plugin.
func NotEnabledNotice(installedName string) string {
	return fmt.Sprintf("Plugin installed but not enabled. Run `hermes plugins enable %s` to activate.", installedName)
}

// CustomSourceWarning is _announce_source's non-catalog warning.
func CustomSourceWarning() string {
	return "Warning: custom (unreviewed) source — not from the Hermes catalog."
}

// InsecureURLWarning is cmd_install's file:// / http:// notice.
func InsecureURLWarning() string {
	return "Warning: Using insecure/local URL scheme. Consider using https:// or git@ for production installs."
}
