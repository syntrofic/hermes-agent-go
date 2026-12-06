package pets

import (
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// ManifestURL is the public petdex manifest (307-redirects to a JSON document on R2).
const ManifestURL = "https://petdex.dev/api/manifest"

const manifestTimeoutSec = 10.0

// ManifestEntry is one pet's row in the manifest.
type ManifestEntry struct {
	Slug, DisplayName, Kind, SubmittedBy, SpritesheetURL, PetJSONURL, ZipURL string
}

// ManifestError is agent.pet.manifest.ManifestError.
type ManifestError struct{ Msg string }

func (e *ManifestError) Error() string { return e.Msg }

func entryFromMap(m *pyval.Map) ManifestEntry {
	get := func(k string) any {
		if v, ok := m.M[k]; ok {
			return v
		}
		return ""
	}
	slugRaw := get("slug")
	dn := get("displayName")
	if pyFalsy(dn) {
		dn = slugRaw
	}
	return ManifestEntry{
		Slug:           strings.TrimSpace(pyval.Str(slugRaw)),
		DisplayName:    pyval.Str(dn),
		Kind:           strOr(get("kind"), "pet"),
		SubmittedBy:    strOr(get("submittedBy"), ""),
		SpritesheetURL: strOr(get("spritesheetUrl"), ""),
		PetJSONURL:     strOr(get("petJsonUrl"), ""),
		ZipURL:         strOr(get("zipUrl"), ""),
	}
}

// FetchManifest is fetch_manifest (no in-process cache: a CLI invocation fetches once).
func FetchManifest(timeoutSec float64) ([]ManifestEntry, error) {
	wrap := func(err error) error { return &ManifestError{"could not fetch petdex manifest: " + err.Error()} }
	if !isSafeURL(ManifestURL) {
		return nil, wrap(fmt.Errorf("Pet manifest URL failed the SSRF safety check: %s", ManifestURL))
	}
	body, err := httpGet(ManifestURL, timeoutSec)
	if err != nil {
		return nil, wrap(err)
	}
	payload, err := pyJSONLoads(body)
	if err != nil {
		return nil, wrap(err)
	}
	var pets []any
	if m, ok := payload.(*pyval.Map); ok {
		pets, ok = m.M["pets"].([]any)
		if !ok {
			pets = nil
		}
	}
	if pets == nil {
		return nil, &ManifestError{"petdex manifest had no 'pets' array"}
	}
	var out []ManifestEntry
	for _, raw := range pets {
		if m, ok := raw.(*pyval.Map); ok {
			if e := entryFromMap(m); e.Slug != "" && e.SpritesheetURL != "" {
				out = append(out, e)
			}
		}
	}
	return out, nil
}

// FindEntry is find_entry (case-insensitive slug match).
func FindEntry(slug string, timeoutSec float64) (*ManifestEntry, error) {
	slug = strings.ToLower(strings.TrimSpace(slug))
	entries, err := FetchManifest(timeoutSec)
	if err != nil {
		return nil, err
	}
	for i := range entries {
		if strings.ToLower(entries[i].Slug) == slug {
			return &entries[i], nil
		}
	}
	return nil, nil
}

// DefaultManifestTimeout is the gallery listing timeout (manifest._DEFAULT_TIMEOUT).
const DefaultManifestTimeout = manifestTimeoutSec
