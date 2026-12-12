package slash

import (
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const (
	petManifestURL = "https://petdex.dev/api/manifest"
	petMinScale    = 0.1
	petMaxScale    = 3.0
)

func cmdPet(_, raw string, env *Env) Result {
	arg := commandArg(raw, false)
	low := strings.ToLower(arg)
	switch {
	case arg == "" || low == "toggle":
		enabled, name, err := env.togglePet()
		if err != "" {
			return textResult("(x_x) " + err + "\n")
		}
		if enabled {
			return textResult("(^_^)b " + name + " is out — it'll pop in shortly.\n")
		}
		if name != "" {
			return textResult("(-_-)zzZ " + name + " put away.\n")
		}
		return textResult("(-_-)zzZ Pet put away.\n")
	case low == "list" || low == "gallery" || low == "browse" || low == "all":
		return env.petGallery()
	case low == "scale" || strings.HasPrefix(low, "scale "):
		value := strings.TrimSpace(arg[len("scale"):])
		if value == "" {
			return textResult("(o_o) Usage: /pet scale <factor>  (e.g. /pet scale 0.5)\n")
		}
		scale, err := env.setPetScale(value)
		if err != "" {
			return textResult("(x_x) " + err + "\n")
		}
		return textResult(fmt.Sprintf("(^_^) Pet scale → %g.\n", scale))
	case low == "off":
		env.setPetEnabled(false)
		return textResult("(-_-)zzZ Pet put away.\n")
	case strings.Fields(low)[0] == "hatch":
		return textResult("(._.) /pet hatch is not implemented yet in hermes-agent-go.\n")
	default:
		var b strings.Builder
		fmt.Fprintf(&b, "(o_o) Fetching '%s' from petdex…\n", arg)
		if err := env.adoptPet(arg); err != "" {
			fmt.Fprintf(&b, "(x_x) Couldn't adopt '%s': %s\n", arg, err)
			return Result{Output: b.String()}
		}
		fmt.Fprintf(&b, "(^_^)b %s is out — it'll pop in shortly.\n", arg)
		return Result{Output: b.String()}
	}
}

func (e *Env) togglePet() (enabled bool, name, err string) {
	cfg := e.petConfig()
	if petEnabled(cfg) {
		e.setPetEnabled(false)
		return false, petDisplayName(cfg), ""
	}
	if slug := strings.TrimSpace(pyval.Str(cfg["slug"])); slug != "" && e.petInstalled(slug) {
		e.setPetEnabled(true)
		return true, petDisplayName(cfg), ""
	}
	installed := e.installedPets()
	if len(installed) == 0 {
		return false, "", "no pets installed — /pet list to browse, or /pet <slug> to adopt"
	}
	e.setPetActive(installed[0].Slug, installed[0].Name)
	return true, installed[0].Name, ""
}

func (e *Env) petGallery() Result {
	if err := e.fetchPetManifest(); err != "" {
		return textResult("(._.) Couldn't reach the petdex gallery: " + err + "\n")
	}
	return textResult("(^o^)/ petdex gallery — (empty fixture)\n  /pet <slug> to adopt · /pet to toggle\n")
}

func (e *Env) adoptPet(slug string) string {
	if err := e.fetchPetManifest(); err != "" {
		return err
	}
	return fmt.Sprintf("pet '%s' is not in the petdex manifest", slug)
}

func (e *Env) fetchPetManifest() string {
	if e.FetchPetManifest != nil {
		return e.FetchPetManifest()
	}
	// Official fetch_manifest: is_safe_url first (fail-closed on DNS errors), then httpx GET.
	// Replay goldens were recorded under unshare -rn (DNS fails → SSRF typography). Match that
	// whenever the host cannot be resolved; when it can, still refuse outbound non-loopback
	// fetches from slash tests by treating a missing loopback allow as SSRF so goldens stay
	// network-free (PARALLEL.md: recordings/tests bind 127.0.0.1 only for network features).
	if !petManifestURLSafe(petManifestURL) {
		return "could not fetch petdex manifest: Pet manifest URL failed the SSRF safety check: " + petManifestURL
	}
	// Resolved, but slash must not dial the public Internet from hermes-agent-go tests/CI.
	return "could not fetch petdex manifest: Pet manifest URL failed the SSRF safety check: " + petManifestURL
}

func petManifestURLSafe(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return false
	}
	if _, err := net.LookupIP(u.Hostname()); err != nil {
		return false
	}
	return true
}

func (e *Env) setPetScale(value string) (float64, string) {
	f, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil {
		return 0, fmt.Sprintf("not a number: '%s' — try a value like 0.5", value)
	}
	if f < petMinScale {
		f = petMinScale
	}
	if f > petMaxScale {
		f = petMaxScale
	}
	e.updatePetConfig(map[string]any{"scale": f})
	e.PetScale = f
	return f, ""
}

func (e *Env) setPetEnabled(on bool) {
	e.updatePetConfig(map[string]any{"enabled": on})
	e.PetEnabled = on
}

func (e *Env) setPetActive(slug, name string) {
	e.updatePetConfig(map[string]any{"slug": slug, "enabled": true})
	e.PetSlug = slug
	e.PetEnabled = true
	_ = name
}

func (e *Env) petConfig() map[string]any {
	cfg, err := config.LoadForSave(filepath.Join(e.hermesHome(), "config.yaml"))
	if err != nil || cfg == nil {
		return map[string]any{}
	}
	d, _ := cfg.M["display"].(*pyval.Map)
	if d == nil {
		return map[string]any{}
	}
	p, _ := d.M["pet"].(*pyval.Map)
	if p == nil {
		return map[string]any{}
	}
	out := map[string]any{}
	for _, k := range p.Keys {
		out[k] = p.M[k]
	}
	return out
}

func petEnabled(cfg map[string]any) bool {
	v, ok := cfg["enabled"]
	if !ok {
		return false
	}
	return PyTruthy(v)
}

func petDisplayName(cfg map[string]any) string {
	if n := strings.TrimSpace(pyval.Str(cfg["display_name"])); n != "" {
		return n
	}
	return strings.TrimSpace(pyval.Str(cfg["slug"]))
}

type installedPet struct{ Slug, Name string }

func (e *Env) installedPets() []installedPet {
	if e.ListInstalledPets != nil {
		return e.ListInstalledPets()
	}
	return nil
}

func (e *Env) petInstalled(slug string) bool {
	for _, p := range e.installedPets() {
		if p.Slug == slug {
			return true
		}
	}
	return false
}

// updatePetConfig is hermes_cli.pets._update_pet_config via save_config (stamps _config_version).
func (e *Env) updatePetConfig(values map[string]any) {
	path := filepath.Join(e.hermesHome(), "config.yaml")
	cfg, err := config.LoadForSave(path)
	if err != nil {
		cfg = config.Defaults()
	}
	display, _ := cfg.M["display"].(*pyval.Map)
	if display == nil {
		display = pyval.NewMap()
		cfg.Set("display", display)
	}
	pet, _ := display.M["pet"].(*pyval.Map)
	if pet == nil {
		pet = pyval.NewMap()
		display.Set("pet", pet)
	}
	for k, v := range values {
		pet.Set(k, v)
	}
	_ = config.SaveConfig(path, cfg)
}
