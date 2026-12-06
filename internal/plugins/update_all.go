package plugins

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/version"
)

// ScanInstalledForUpdates builds CheckResult rows for update-all / plan without
// hitting production remotes: catalog pins via LookupCatalogEntry (fixture+cache);
// non-catalog git rows are left unknown (nil update_available) unless pinned
// (update_available=false). Pip entry-points are not scanned here.
func ScanInstalledForUpdates(home string) []CheckResult {
	root := UserPluginsDir(home)
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	meta := ReadInstallMetadata(home)
	var out []CheckResult
	for _, de := range ents {
		if !de.IsDir() || strings.HasPrefix(de.Name(), ".") {
			continue
		}
		name := de.Name()
		dir := filepath.Join(root, name)
		if !IsPluginDir(dir) {
			continue
		}
		rec := meta[name]
		if rec == nil {
			rec = map[string]any{}
		}
		out = append(out, checkInstalledRow(home, name, dir, rec))
	}
	return out
}

func checkInstalledRow(home, name, dir string, rec map[string]any) CheckResult {
	r := CheckResult{Name: name, Current: asString(rec["revision"])}
	if sidecar := CatalogInstallRecordForDir(home, dir); sidecar != nil {
		r.Klass = "catalog"
		catName := asString(sidecar["catalog_name"])
		entry := LookupCatalogEntry(home, catName)
		if entry == nil {
			r.Reason = "catalog entry is unavailable; installed pin retained"
			return r
		}
		r.Latest = entry.SHA
		r.MinHermes = entry.RequiresHermes
		avail := !AtCatalogPin(sidecar, entry.SHA)
		r.UpdateAvailable = &avail
		return r
	}
	if b, _ := rec["pinned"].(bool); b {
		r.Klass = "git"
		f := false
		r.UpdateAvailable = &f
		cur := r.Current
		if len(cur) > 12 {
			cur = cur[:12]
		}
		if cur == "" {
			cur = "sha"
		}
		r.Reason = "pinned @ " + cur
		return r
	}
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err != nil {
		r.Klass = "manual"
		r.Reason = "no provenance; not auto-updatable"
		return r
	}
	// Git without network probe: unknown.
	r.Klass = "git"
	r.Reason = "remote not checked (offline scan)"
	return r
}

// SnapshotInstallRecords maps plugin name → install metadata row (for PlanUpdateAll).
func SnapshotInstallRecords(home string) map[string]map[string]any {
	meta := ReadInstallMetadata(home)
	out := map[string]map[string]any{}
	for k, v := range meta {
		out[k] = v
	}
	return out
}

// UpdateAllOptions are cmd_update_all flags.
type UpdateAllOptions struct {
	Yes         bool
	Interactive bool // TTY present
}

// UpdateAllOutcome is one per-plugin result for the summary.
type UpdateAllOutcome struct {
	Name   string
	Status string // updated / current / failed
	Detail string
}

// UpdateAll is official cmd_update_all write path: scan → plan → confirm → UpdatePlugin each.
// log receives progress lines (plain). Returns outcomes and whether any failed.
func UpdateAll(ctx context.Context, home string, opts UpdateAllOptions, log io.Writer, ask func(prompt string) bool) (outcomes []UpdateAllOutcome, anyFailed bool, err error) {
	if log == nil {
		log = io.Discard
	}
	fmt.Fprintln(log, UpdateAllCheckingLine())
	results := ScanInstalledForUpdates(home)
	plan := PlanUpdateAll(results, SnapshotInstallRecords(home), version.Version)
	if len(plan.Movable) == 0 {
		for _, sk := range plan.Skipped {
			fmt.Fprintln(log, "  "+FormatUpdateAllSkipLine(sk.Row.Name, sk.Row.Klass, sk.Reason))
		}
		fmt.Fprintln(log, UpdateAllNoneToApplyLine())
		return nil, false, nil
	}
	fmt.Fprint(log, "\n"+FormatUpdateAllPlanTable(plan.Movable))
	for _, sk := range plan.Skipped {
		fmt.Fprintln(log, "  "+FormatUpdateAllSkipLine(sk.Row.Name, sk.Row.Klass, sk.Reason))
	}
	count := len(plan.Movable)
	if !opts.Yes {
		if !opts.Interactive {
			return nil, false, fmt.Errorf("%s", UpdateAllNoTTYRefuse(count))
		}
		if ask == nil || !ask(UpdateAllConfirmPrompt(count)) {
			fmt.Fprintln(log, UpdateAllCancelledLine())
			return nil, false, nil
		}
	}
	for _, row := range plan.Movable {
		fmt.Fprintln(log, UpdateAllSectionHeader(row.Name))
		dir := filepath.Join(UserPluginsDir(home), row.Name)
		_, moved, uerr := UpdatePlugin(ctx, home, row.Name, dir, UpdatePluginOptions{
			Force:       opts.Yes,
			Interactive: opts.Interactive,
			AskYes:      ask,
		})
		oc := UpdateAllOutcome{Name: row.Name}
		if uerr != nil {
			oc.Status = "failed"
			oc.Detail = ShortUpdateFailureDetail(uerr.Error())
			anyFailed = true
		} else if moved {
			oc.Status = "updated"
			cur, lat := row.Current, row.Latest
			if len(cur) > 8 {
				cur = cur[:8]
			}
			if len(lat) > 8 {
				lat = lat[:8]
			}
			oc.Detail = cur + ".." + lat
		} else {
			oc.Status = "current"
		}
		outcomes = append(outcomes, oc)
	}
	return outcomes, anyFailed, nil
}
