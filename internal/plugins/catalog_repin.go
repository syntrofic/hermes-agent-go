package plugins

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// RepinResult is official RepinResult.
type RepinResult struct {
	SHA           string
	Changed       bool
	InstalledName string
	Warnings      []string
}

// ErrRepinConsentRequired is official RepinConsentRequired (nothing changed on disk).
type ErrRepinConsentRequired struct {
	Name  string
	SHA   string
	Delta map[string][]string
}

func (e *ErrRepinConsentRequired) Error() string {
	return RepinConsentRequiredMessage(e.Name, e.SHA, e.Delta)
}

// RepinOptions controls interactive surface-widening consent.
type RepinOptions struct {
	Interactive bool
	Force       bool
	// AskYes answers "Apply this update? [y/N]: " when Interactive.
	AskYes func(prompt string) bool
	// ConsentCb overrides the default widening UI+ask. Nil → UpdateCatalogPlugin default.
	ConsentCb func(delta map[string][]string) bool
	// WidenLog receives widening UI lines (header / delta / non-interactive refuse).
	WidenLog io.Writer
}

// RepinCatalogPlugin is official repin_catalog_plugin write path:
// lookup catalog pin (fixture + cache), refuse missing / removed / held-Hermes,
// no-op when already at pin, preview the new pin for surface-widening consent,
// else force-reinstall at the catalog SHA and rewrite catalog metadata.
func RepinCatalogPlugin(ctx context.Context, home, dir string, sidecar map[string]any, opts RepinOptions) (RepinResult, error) {
	var out RepinResult
	catalogName := strings.TrimSpace(asString(sidecar["catalog_name"]))
	if catalogName == "" {
		return out, fmt.Errorf("%s", CatalogNoLongerInCatalogError(""))
	}
	entry := LookupCatalogEntry(home, catalogName)
	if entry == nil {
		return out, fmt.Errorf("%s", CatalogNoLongerInCatalogError(catalogName))
	}
	if msg := RefuseIfInstalledRemoved(home, catalogName, dir); msg != "" {
		return out, fmt.Errorf("%s", msg)
	}
	if AtCatalogPin(sidecar, entry.SHA) {
		out.SHA = entry.SHA
		out.Changed = false
		out.InstalledName = filepath.Base(dir)
		return out, nil
	}
	if held := CatalogHermesError(*entry); held != "" {
		return out, fmt.Errorf("%s", CatalogRepinHeldHermesError(
			catalogName, entry.SHA, held, asString(sidecar["sha"]), "hermes update"))
	}

	installedSurface := PluginSurface(LoadPluginManifestMap(dir), dir)
	if err := previewRepinConsent(ctx, home, catalogName, entry, installedSurface, opts); err != nil {
		return out, err
	}

	enable := false
	res, err := InstallFromGit(ctx, home, entry.InstallIdentifier(), InstallOptions{
		Force:  true,
		Enable: &enable,
		Ref:    entry.SHA,
		Catalog: &CatalogInstallBlock{
			Name: entry.Name,
			Repo: entry.Repo,
			Tier: entry.Tier,
			Pin:  entry.SHA,
		},
	})
	if err != nil {
		return out, err
	}
	out.SHA = entry.SHA
	out.Changed = true
	out.InstalledName = res.InstalledName
	if out.InstalledName == "" {
		out.InstalledName = filepath.Base(dir)
	}
	return out, nil
}

func previewRepinConsent(ctx context.Context, home, catalogName string, entry *CatalogEntry, installedSurface map[string]map[string]struct{}, opts RepinOptions) error {
	gitExe, err := exec.LookPath("git")
	if err != nil {
		return fmt.Errorf("git is not installed or not in PATH.")
	}
	gitURL, subdir, err := ResolveGitURL(entry.InstallIdentifier())
	if err != nil {
		return err
	}
	pluginsDir := UserPluginsDir(home)
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(pluginsDir, ".repin-preview-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	tmpClone := filepath.Join(tmp, "plugin")
	cloneURL := gitURL
	if rewriteGitURLForTest != nil {
		cloneURL = rewriteGitURLForTest(gitURL)
	}
	if _, err := clonePluginRepo(ctx, gitExe, tmpClone, cloneURL, entry.SHA, subdir); err != nil {
		return err
	}
	previewTarget := tmpClone
	if subdir != "" {
		previewTarget = filepath.Join(tmpClone, filepath.FromSlash(strings.Trim(subdir, "/")))
	}
	delta := SurfaceDelta(installedSurface, PluginSurface(LoadPluginManifestMap(previewTarget), previewTarget))
	if len(delta) == 0 {
		return nil
	}
	log := opts.WidenLog
	if log == nil {
		log = io.Discard
	}
	// Caller (UpdateCatalogPlugin / CLI) may already print; ConsentCb owns the ask.
	if opts.ConsentCb != nil && opts.ConsentCb(delta) {
		return nil
	}
	return &ErrRepinConsentRequired{Name: catalogName, SHA: entry.SHA, Delta: delta}
}

// UpdateCatalogPlugin is cmd_update_catalog: progress + widening UI + repin.
func UpdateCatalogPlugin(ctx context.Context, home, name, dir string, opts RepinOptions) (line string, changed bool, err error) {
	sidecar := CatalogInstallRecordForDir(home, dir)
	if sidecar == nil {
		return "", false, fmt.Errorf("not a catalog install")
	}
	log := opts.WidenLog
	if log == nil {
		log = io.Discard
	}
	if opts.ConsentCb == nil {
		opts.ConsentCb = func(delta map[string][]string) bool {
			fmt.Fprintln(log)
			fmt.Fprintln(log, "  "+CatalogRepinWideningHeader(name))
			for _, line := range SurfaceDeltaLines(delta) {
				fmt.Fprintln(log, "    "+line)
			}
			if !opts.Interactive {
				fmt.Fprintln(log, "  "+CatalogRepinNonInteractiveRefuse())
				return false
			}
			if opts.AskYes != nil {
				return opts.AskYes("  Apply this update? [y/N]: ")
			}
			return false
		}
	}
	result, err := RepinCatalogPlugin(ctx, home, dir, sidecar, opts)
	if err != nil {
		return "", false, err
	}
	if result.Changed {
		return CatalogUpdatedToPinLine(result.InstalledName, result.SHA), true, nil
	}
	return CatalogAlreadyAtPinLine(result.InstalledName, result.SHA), false, nil
}
