package pets

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const downloadTimeoutSec = 60.0

// StoreError is PetStoreError.
type StoreError struct{ Msg string }

func (e *StoreError) Error() string { return e.Msg }

// InstalledPet is a pet present on disk.
type InstalledPet struct {
	Slug, DisplayName, Description string
	Directory, Spritesheet         string
	CreatedBy                      string
}

// Exists reports whether the spritesheet file is on disk.
func (p *InstalledPet) Exists() bool { return isFile(p.Spritesheet) }

func isFile(p string) bool { st, err := os.Stat(p); return err == nil && st.Mode().IsRegular() }
func isDir(p string) bool  { st, err := os.Stat(p); return err == nil && st.IsDir() }

// Dir is pets_dir(): HERMES_HOME/pets, created on demand.
func Dir() string {
	d := filepath.Join(home.Dir(), "pets")
	_ = os.MkdirAll(d, 0o755)
	return d
}

func thumbPath(slug string) string {
	d := filepath.Join(Dir(), ".thumbs")
	_ = os.MkdirAll(d, 0o755)
	return filepath.Join(d, slug+".png")
}

func readPetJSON(dir string) *pyval.Map {
	p := filepath.Join(dir, "pet.json")
	if !isFile(p) {
		return pyval.NewMap()
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return pyval.NewMap()
	}
	b = []byte(strings.TrimPrefix(string(b), "\ufeff"))
	if !utf8.Valid(b) {
		return pyval.NewMap()
	}
	v, err := pyJSONLoads(b)
	if err != nil {
		return pyval.NewMap()
	}
	if m, ok := v.(*pyval.Map); ok {
		return m
	}
	return pyval.NewMap() // official crashes on a non-object pet.json (D-05-004)
}

func writePetJSON(dir string, meta *pyval.Map) error {
	return os.WriteFile(filepath.Join(dir, "pet.json"), []byte(dumpsIndent2(meta)), 0o644)
}

func resolveSpritesheet(dir string, meta *pyval.Map) string {
	declared := strings.TrimSpace(strOr(meta.M["spritesheetPath"], ""))
	names := []string{"spritesheet.webp", "spritesheet.png", "sprite.webp", "sprite.png"}
	if declared != "" {
		names = append([]string{declared}, names...)
	}
	for _, n := range names {
		p := n
		if !filepath.IsAbs(n) {
			p = filepath.Join(dir, n)
		}
		if isFile(p) {
			return p
		}
	}
	return filepath.Join(dir, "spritesheet.webp")
}

// SafeSlug is _safe_slug: pathlib Path(slug.strip()).name, "" for "", "." and "..".
func SafeSlug(slug string) string {
	name := ""
	for _, part := range strings.Split(strings.TrimSpace(slug), "/") {
		if part != "" && part != "." {
			name = part
		}
	}
	if name == ".." {
		return ""
	}
	return name
}

// LoadPet is load_pet.
func LoadPet(slug string) *InstalledPet {
	slug = SafeSlug(slug)
	if slug == "" {
		return nil
	}
	dir := filepath.Join(Dir(), slug)
	if !isDir(dir) {
		return nil
	}
	meta := readPetJSON(dir)
	return &InstalledPet{
		Slug: slug, DisplayName: strOr(meta.M["displayName"], slug), Description: strOr(meta.M["description"], ""),
		CreatedBy: strOr(meta.M["createdBy"], ""), Directory: dir, Spritesheet: resolveSpritesheet(dir, meta),
	}
}

func usablePet(slug string) *InstalledPet {
	if p := LoadPet(slug); p != nil && p.Exists() {
		return p
	}
	return nil
}

// Installed is installed_pets: every pet dir holding a usable spritesheet, sorted.
func Installed() []*InstalledPet {
	entries, _ := os.ReadDir(Dir())
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	var out []*InstalledPet
	for _, n := range names {
		if !isDir(filepath.Join(Dir(), n)) {
			continue
		}
		if p := usablePet(n); p != nil {
			out = append(out, p)
		}
	}
	return out
}

// ResolveActive is resolve_active_pet.
func ResolveActive(configured string) *InstalledPet {
	if configured != "" {
		if p := usablePet(strings.TrimSpace(configured)); p != nil {
			return p
		}
	}
	if all := Installed(); len(all) > 0 {
		return all[0]
	}
	return nil
}

// Install is install_pet: download slug from the manifest; idempotent unless force.
func Install(slug string, force bool) (*InstalledPet, error) {
	slug = SafeSlug(slug)
	if slug == "" {
		return nil, &StoreError{"invalid pet slug"}
	}
	if !force {
		if p := usablePet(slug); p != nil {
			return p, nil
		}
	}
	entry, err := FindEntry(slug, downloadTimeoutSec)
	if err != nil {
		return nil, err
	}
	if entry == nil {
		return nil, &StoreError{"pet '" + slug + "' is not in the petdex manifest"}
	}
	if !isPetdexHost(entry.SpritesheetURL) {
		return nil, &StoreError{"refusing non-petdex spritesheet host for '" + slug + "'"}
	}
	dir := filepath.Join(Dir(), slug)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, &StoreError{err.Error()}
	}
	ext := ".webp"
	if strings.HasSuffix(strings.SplitN(strings.ToLower(entry.SpritesheetURL), "?", 2)[0], ".png") {
		ext = ".png"
	}
	sprite := filepath.Join(dir, "spritesheet"+ext)
	if err := download(entry.SpritesheetURL, sprite, downloadTimeoutSec); err != nil {
		return nil, &StoreError{"download failed for " + entry.SpritesheetURL + ": " + err.Error()}
	}
	meta := pyval.NewMap()
	if entry.PetJSONURL != "" && isPetdexHost(entry.PetJSONURL) {
		if body, err := httpGet(entry.PetJSONURL, downloadTimeoutSec); err == nil {
			if v, err := pyJSONLoads(body); err == nil {
				if m, ok := v.(*pyval.Map); ok {
					meta = m
				}
			}
		}
	}
	if len(meta.Keys) == 0 {
		meta.Set("id", slug)
		meta.Set("displayName", entry.DisplayName)
		meta.Set("description", "")
	}
	meta.Set("spritesheetPath", filepath.Base(sprite))
	if _, ok := meta.M["id"]; !ok {
		meta.Set("id", slug)
	}
	if _, ok := meta.M["displayName"]; !ok {
		meta.Set("displayName", entry.DisplayName)
	}
	if err := writePetJSON(dir, meta); err != nil {
		return nil, &StoreError{err.Error()}
	}
	if p := usablePet(slug); p != nil {
		return p, nil
	}
	return nil, &StoreError{"install of '" + slug + "' did not produce a spritesheet"}
}

// Remove is remove_pet: deletes the pet dir (and its cached thumb); true if removed.
func Remove(slug string) bool {
	slug = SafeSlug(slug)
	if slug == "" {
		return false
	}
	if err := os.Remove(thumbPath(slug)); err != nil && !errors.Is(err, os.ErrNotExist) {
		_ = err
	}
	dir := filepath.Join(Dir(), slug)
	if !isDir(dir) {
		return false
	}
	_ = os.RemoveAll(dir)
	_, err := os.Lstat(dir)
	return errors.Is(err, os.ErrNotExist)
}
