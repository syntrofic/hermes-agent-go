package plugins

import (
	"fmt"
	"strings"
)

// CheckResult mirrors official plugins_updates.CheckResult (local fields only).
// UpdateAvailable uses a tri-state: nil unknown, &true / &false known.
type CheckResult struct {
	Name            string
	Klass           string
	Current         string // empty → JSON null
	Latest          string
	UpdateAvailable *bool
	NeedsTrusting   string
	MinHermes       string
	Reason          string
}

// ToJSON is official CheckResult.to_json shape.
func (r CheckResult) ToJSON() map[string]any {
	out := map[string]any{
		"name":             r.Name,
		"class":            r.Klass,
		"current":          nullIfEmptyStr(r.Current),
		"latest":           nullIfEmptyStr(r.Latest),
		"update_available": nil,
		"needs_trusting":   nullIfEmptyStr(r.NeedsTrusting),
		"min_hermes":       nullIfEmptyStr(r.MinHermes),
		"reason":           r.Reason,
	}
	if r.UpdateAvailable != nil {
		out["update_available"] = *r.UpdateAvailable
	}
	return out
}

func nullIfEmptyStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// LocalProvenance is a fixture Provenance for check_local_provenance (no git).
type LocalProvenance struct {
	Name             string
	Klass            string
	Row              map[string]any // sidecar row when present
	ClaimedUpdateURL string         // from fixture manifest; empty = none
	HasClaimedURL    bool           // distinguish absent vs empty after strip
	Linked           bool           // self-cloned symlink/junction (fixture flag)
	RealPath         string         // for linked next-step typography
}

// ClaimedUpdateURLFromManifest is official _read_manifest_field("update_url")
// over an already-loaded manifest map (no disk / no network).
func ClaimedUpdateURLFromManifest(manifest map[string]any) (value string, ok bool) {
	if manifest == nil {
		return "", false
	}
	v, exists := manifest["update_url"]
	if !exists || v == nil {
		return "", false
	}
	s, isStr := v.(string)
	if !isStr {
		return "", false
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", false
	}
	return s, true
}

// UpdateURLNewTrustReason is needs_trusting when a pulled commit introduces
// update_url where none was saved at install.
func UpdateURLNewTrustReason(claimed string) string {
	return fmt.Sprintf("manifest declares update_url %s but no url was saved at install; run `hermes plugins trust-update-url` after review",
		pyQuote(claimed))
}

// ProvenanceDriftReason is official drift CheckResult.reason typography.
func ProvenanceDriftReason(source any) string {
	return fmt.Sprintf("provenance drift — sidecar records %s but the dir has no .git; reinstall from the recorded source",
		pyRepr(source))
}

// pyRepr approximates Python !r for update/provenance messages.
func pyRepr(v any) string {
	if v == nil {
		return "None"
	}
	if s, ok := v.(string); ok {
		return pyQuote(s)
	}
	return pyQuote(fmt.Sprint(v))
}

// UpdateURLMismatchReasonClaimed is mismatch typography; claimedOK=false → Python None.
func UpdateURLMismatchReasonClaimed(saved string, claimed string, claimedOK bool) string {
	claimedRepr := "None"
	if claimedOK {
		claimedRepr = pyQuote(claimed)
	}
	return fmt.Sprintf("update_url mismatch: saved %s, manifest declares %s; run `hermes plugins trust-update-url` after review",
		pyQuote(saved), claimedRepr)
}

// CheckLocalProvenance is official check_local_provenance over fixture inputs.
// Never fetches, never runs git, never writes sidecar.
func CheckLocalProvenance(prov LocalProvenance) CheckResult {
	result := CheckResult{Name: prov.Name, Klass: prov.Klass}

	switch prov.Klass {
	case ProvenanceManual:
		result.Reason = "no provenance; not auto-updatable"
		return result
	case ProvenanceDrift:
		var src any
		if prov.Row != nil {
			src = prov.Row["source"]
		}
		result.Reason = ProvenanceDriftReason(src)
		return result
	case ProvenanceSelfCloned:
		result.Reason = SelfClonedNextStep(prov.RealPath, prov.Linked)
		return result
	}

	row := prov.Row
	if row == nil {
		row = map[string]any{}
	}
	if rev, ok := row["revision"].(string); ok && strings.TrimSpace(rev) != "" {
		result.Current = strings.TrimSpace(rev)
	}
	if pinned, ok := row["pinned"].(bool); ok && pinned {
		falseVal := false
		result.UpdateAvailable = &falseVal
		sha := result.Current
		if len(sha) > 12 {
			sha = sha[:12]
		}
		if sha == "" {
			sha = "sha"
		}
		result.Reason = "pinned @ " + sha
		return result
	}

	saved := ""
	hasSaved := false
	if v, ok := row["update_url"]; ok && v != nil {
		if s, ok := v.(string); ok {
			s = strings.TrimSpace(s)
			if s != "" {
				saved = s
				hasSaved = true
			}
		}
	}

	claimed := ""
	hasClaimed := prov.HasClaimedURL
	if hasClaimed {
		claimed = strings.TrimSpace(prov.ClaimedUpdateURL)
		if claimed == "" {
			hasClaimed = false
		}
	}

	if !hasSaved && hasClaimed {
		result.NeedsTrusting = UpdateURLNewTrustReason(claimed)
		return result
	}
	if hasSaved && (!hasClaimed || claimed != saved) {
		result.NeedsTrusting = UpdateURLMismatchReasonClaimed(saved, claimed, hasClaimed)
		return result
	}

	return result
}

// FormatCheckUpdateStatus is non-TTY Status column for check-updates (Rich tags stripped).
// held is HeldForNewerHermes output when update is available but Hermes is too old.
func FormatCheckUpdateStatus(r CheckResult, held string) string {
	if r.NeedsTrusting != "" {
		return "needs fixing\n" + r.NeedsTrusting
	}
	if r.UpdateAvailable != nil && *r.UpdateAvailable {
		if held != "" {
			return "update available after updating Hermes\n" + held
		}
		return "update available"
	}
	if r.UpdateAvailable != nil && !*r.UpdateAvailable {
		return "up to date"
	}
	reason := r.Reason
	if reason == "" {
		return "unknown\n"
	}
	return "unknown\n" + reason
}

// CheckUpdatesFooter is official check-updates footer (non-TTY).
func CheckUpdatesFooter() string {
	return "Check-only. Apply with: hermes plugins update <name>, or hermes plugins update to update them all"
}

// FormatCheckUpdateCurrent truncates revision for the Current column ([:12] or "-").
func FormatCheckUpdateCurrent(current string) string {
	if current == "" {
		return "-"
	}
	if len(current) > 12 {
		return current[:12]
	}
	return current
}
