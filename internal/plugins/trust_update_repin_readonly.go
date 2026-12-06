package plugins

import (
	"fmt"
	"strings"
)

// TrustUpdateURL outcomes for PlanTrustUpdateURL (no sidecar write).
const (
	TrustUpdateRefuseNoRow   = "refuse_no_row"
	TrustUpdateNothing       = "nothing"
	TrustUpdateRefuseHTTPS   = "refuse_https"
	TrustUpdateWouldTrust    = "would_trust"
)

// TrustUpdateURLPlan is the fixture plan result for cmd_trust_update_url.
type TrustUpdateURLPlan struct {
	Outcome string
	Message string
	OldURL  string // display form (none) or saved
	NewURL  string // display form (none) or claimed after https normalize
}

// TrustUpdateNoProvenanceError is cmd_trust_update_url's missing-row refuse.
func TrustUpdateNoProvenanceError(name string) string {
	return fmt.Sprintf(
		"Error: Plugin '%s' has no provenance row — nothing to trust. Reinstall it instead.",
		name)
}

// TrustUpdateNothingMessage is cmd_trust_update_url when saved == claimed.
func TrustUpdateNothingMessage(name string) string {
	return fmt.Sprintf("Nothing to trust: '%s' has no update_url mismatch.", name)
}

// TrustUpdateHTTPSRefuseError is cmd_trust_update_url when https_update_url fails.
// errDetail is the ValueError text (e.g. from HTTPSUpdateURL).
func TrustUpdateHTTPSRefuseError(name, errDetail string) string {
	return fmt.Sprintf("Error: Plugin '%s' %s. Not trusted.", name, errDetail)
}

// TrustUpdateSuccessLines is cmd_trust_update_url success typography (no write).
// nil-ish URLs render as "(none)".
func TrustUpdateSuccessLines(name, oldURL, newURL string) string {
	oldDisp := oldURL
	if oldDisp == "" {
		oldDisp = "(none)"
	}
	newDisp := newURL
	if newDisp == "" {
		newDisp = "(none)"
	}
	return fmt.Sprintf("✓ Trusted %s update_url:\n  old: %s\n  new: %s", name, oldDisp, newDisp)
}

// PlanTrustUpdateURL mirrors cmd_trust_update_url over fixtures.
// hasRow=false → refuse; saved/claimed use official "or None" (empty string → absent).
// Compare before https normalize; does not write sidecar metadata.
func PlanTrustUpdateURL(name string, hasRow bool, saved string, savedPresent bool, claimed string, claimedPresent bool) TrustUpdateURLPlan {
	if !hasRow {
		return TrustUpdateURLPlan{
			Outcome: TrustUpdateRefuseNoRow,
			Message: TrustUpdateNoProvenanceError(name),
		}
	}
	// Official: saved = row.get("update_url") or None; claimed = manifest.get or None
	// (empty string is falsy → None). Compare before https normalize.
	var savedPtr *string
	if savedPresent && saved != "" {
		savedPtr = &saved
	}
	var claimedPtr *string
	if claimedPresent && claimed != "" {
		claimedPtr = &claimed
	}
	same := (savedPtr == nil && claimedPtr == nil) ||
		(savedPtr != nil && claimedPtr != nil && *savedPtr == *claimedPtr)
	if same {
		oldDisp, newDisp := "", ""
		if savedPtr != nil {
			oldDisp = *savedPtr
		}
		if claimedPtr != nil {
			newDisp = *claimedPtr
		}
		return TrustUpdateURLPlan{
			Outcome: TrustUpdateNothing,
			Message: TrustUpdateNothingMessage(name),
			OldURL:  oldDisp,
			NewURL:  newDisp,
		}
	}
	oldDisp := ""
	if savedPtr != nil {
		oldDisp = *savedPtr
	}
	newDisp := ""
	if claimedPtr != nil {
		norm, err := HTTPSUpdateURL(*claimedPtr)
		if err != nil {
			return TrustUpdateURLPlan{
				Outcome: TrustUpdateRefuseHTTPS,
				Message: TrustUpdateHTTPSRefuseError(name, err.Error()),
				OldURL:  oldDisp,
			}
		}
		newDisp = norm
	}
	return TrustUpdateURLPlan{
		Outcome: TrustUpdateWouldTrust,
		Message: TrustUpdateSuccessLines(name, oldDisp, newDisp),
		OldURL:  oldDisp,
		NewURL:  newDisp,
	}
}

// CatalogRepin outcomes for PlanCatalogRepinGate (no clone / no write).
const (
	CatalogRepinMissingEntry = "missing_entry"
	CatalogRepinRemoved      = "removed"
	CatalogRepinAlreadyAtPin = "already_at_pin"
	CatalogRepinHeldHermes   = "held_hermes"
	CatalogRepinWouldRepin   = "would_repin"
	CatalogRepinConsentNeed  = "consent_required"
)

// CatalogRepinPlan is the fixture gate result before any clone/write.
type CatalogRepinPlan struct {
	Outcome string
	Message string
}

// CatalogNoLongerInCatalogError is repin_catalog_plugin's missing-entry refuse.
func CatalogNoLongerInCatalogError(catalogName string) string {
	return fmt.Sprintf(
		"Plugin '%s' is no longer in the catalog — it may have been removed. "+
			"See `hermes plugins info` and the removed blocklist.",
		catalogName)
}

// CatalogRepinHeldHermesError is the held-for-newer-Hermes refuse (no apply).
// held is CatalogHermesError-style text; updateCmd is recommended_update_command.
func CatalogRepinHeldHermesError(catalogName, newSHA, held, installedSHA, updateCmd string) string {
	if updateCmd == "" {
		updateCmd = "hermes update"
	}
	newShort := shortSHA8(newSHA)
	oldShort := shortSHA8(installedSHA)
	if oldShort == "" {
		oldShort = "its installed version"
	}
	return fmt.Sprintf(
		"Update of %s to %s not applied: %s %s stays at %s; the update is available after "+
			"you update Hermes (`%s`).",
		catalogName, newShort, held, catalogName, oldShort, updateCmd)
}

// CatalogAlreadyAtPinLine is cmd_update_catalog's unchanged-pin success typography.
func CatalogAlreadyAtPinLine(installedName, sha string) string {
	return fmt.Sprintf("✓ Plugin %s is already at catalog pin %s.", installedName, shortSHA8(sha))
}

// CatalogUpdatedToPinLine is cmd_update_catalog's moved-pin success typography (no write).
func CatalogUpdatedToPinLine(installedName, sha string) string {
	return fmt.Sprintf("✓ Plugin %s updated to %s.", installedName, shortSHA8(sha))
}

// CatalogRepinCheckingLine is cmd_update_catalog's progress typography.
func CatalogRepinCheckingLine(name string) string {
	return fmt.Sprintf("Checking catalog pin for %s...", name)
}

// CatalogRepinNonInteractiveRefuse is fail-closed when widening without TTY.
func CatalogRepinNonInteractiveRefuse() string {
	return "Non-interactive session: update NOT applied (fail closed). " +
		"Re-run `hermes plugins update` in a terminal to review and confirm."
}

// CatalogRepinWideningHeader is the interactive widening header (no prompt).
func CatalogRepinWideningHeader(name string) string {
	return fmt.Sprintf("The new pin of %s adds:", name)
}

// PlanCatalogRepinGate mirrors repin_catalog_plugin early refuses over fixtures.
// Does not clone, fetch catalog live, write backups, or call consent UI.
// entryPresent=false → missing; removedReason non-empty → removed refuse;
// atPin → already-at-pin; heldHermes non-empty → held; else would_repin or
// consent_required when delta non-empty && !consentGranted.
func PlanCatalogRepinGate(
	catalogName, installedName string,
	entryPresent bool,
	removedReason string,
	atPin bool,
	entrySHA, installedSHA string,
	heldHermes, updateCmd string,
	delta map[string][]string,
	consentGranted bool,
) CatalogRepinPlan {
	if !entryPresent {
		return CatalogRepinPlan{
			Outcome: CatalogRepinMissingEntry,
			Message: CatalogNoLongerInCatalogError(catalogName),
		}
	}
	if removedReason != "" {
		return CatalogRepinPlan{
			Outcome: CatalogRepinRemoved,
			Message: CatalogRemovedRefuseMessage(catalogName, removedReason),
		}
	}
	if atPin {
		name := installedName
		if name == "" {
			name = catalogName
		}
		return CatalogRepinPlan{
			Outcome: CatalogRepinAlreadyAtPin,
			Message: CatalogAlreadyAtPinLine(name, entrySHA),
		}
	}
	if heldHermes != "" {
		return CatalogRepinPlan{
			Outcome: CatalogRepinHeldHermes,
			Message: CatalogRepinHeldHermesError(catalogName, entrySHA, heldHermes, installedSHA, updateCmd),
		}
	}
	if len(delta) > 0 && !consentGranted {
		return CatalogRepinPlan{
			Outcome: CatalogRepinConsentNeed,
			Message: RepinConsentRequiredMessage(catalogName, entrySHA, delta),
		}
	}
	name := installedName
	if name == "" {
		name = catalogName
	}
	return CatalogRepinPlan{
		Outcome: CatalogRepinWouldRepin,
		Message: CatalogUpdatedToPinLine(name, entrySHA),
	}
}

func shortSHA8(sha string) string {
	sha = strings.TrimSpace(sha)
	if sha == "" {
		return ""
	}
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}
