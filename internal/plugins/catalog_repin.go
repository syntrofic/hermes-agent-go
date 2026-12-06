package plugins

import (
	"context"
	"fmt"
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

// RepinOptions controls interactive consent (surface-widening deferred in v1).
type RepinOptions struct {
	Interactive bool
	Force       bool
}

// RepinCatalogPlugin is official repin_catalog_plugin write path (simplified):
// lookup catalog pin (fixture + cache; no network here), refuse missing /
// removed / held-Hermes, no-op when already at pin, else force-reinstall at
// the catalog SHA and rewrite catalog metadata. Surface-widening consent is
// not computed yet (D10); non-interactive still applies the pin move.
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

// UpdateCatalogPlugin is cmd_update_catalog without console I/O.
func UpdateCatalogPlugin(ctx context.Context, home, name, dir string, opts RepinOptions) (line string, changed bool, err error) {
	sidecar := CatalogInstallRecordForDir(home, dir)
	if sidecar == nil {
		return "", false, fmt.Errorf("not a catalog install")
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
