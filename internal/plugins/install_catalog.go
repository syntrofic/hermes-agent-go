package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

)

const catalogSidecarName = ".hermes-catalog.json"

// InstallCatalogEntry is official install_catalog_entry: clone at the catalog pin
// (opts.Ref wins when set) and record catalog provenance.
func InstallCatalogEntry(ctx context.Context, home string, entry CatalogEntry, opts InstallOptions) (InstallResult, error) {
	var out InstallResult
	out.Identifier = entry.Name
	if !opts.AllowRemoved {
		for _, cand := range []string{entry.Name, entry.Repo} {
			if rem := MatchRemoved(cand, LoadRemovedEntries(home)); rem != nil {
				return out, fmt.Errorf("%s", RemovedFromCatalogInstallBlock(entry.Name, rem.Reason, rem.Date))
			}
		}
	}
	if msg := CatalogHermesError(entry); msg != "" {
		return out, fmt.Errorf("%s Update Hermes (`hermes update`) and install again.", msg)
	}
	ref := opts.Ref
	if ref == "" {
		ref = entry.SHA
	}
	opts.Ref = ref
	opts.Catalog = &CatalogInstallBlock{
		Name: entry.Name,
		Repo: entry.Repo,
		Tier: entry.Tier,
		Pin:  entry.SHA,
	}
	id := entry.InstallIdentifier()
	// Bypass the catalog-name branch in InstallFromGit by resolving as a Git URL.
	return installFromGitResolved(ctx, home, id, opts)
}

func writeCatalogSidecar(target string, catalog CatalogInstallBlock, sha string) {
	if sha == "" {
		sha = catalog.Pin
	}
	tier := catalog.Tier
	if tier == "" {
		tier = "community"
	}
	sidecar := map[string]any{
		"catalog_name": catalog.Name,
		"repo":         catalog.Repo,
		"sha":          sha,
		"tier":         tier,
		"installed_at": time.Now().UTC().Format("2006-01-02T15:04:05Z"),
	}
	raw, err := json.MarshalIndent(sidecar, "", "  ")
	if err != nil {
		return
	}
	raw = append(raw, '\n')
	_ = os.WriteFile(filepath.Join(target, catalogSidecarName), raw, 0o644)
}
