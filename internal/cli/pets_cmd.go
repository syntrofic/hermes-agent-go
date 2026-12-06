package cli

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"math/big"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/syntrofic/hermes-agent-go/internal/argparse"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pets"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// hermes pets — official hermes_cli/pets.py (v0.23.6) over internal/pets.

func init() {
	Register("pets", cmdPetsHelp)
	Register("pets list", cmdPetsList)
	Register("pets install", cmdPetsInstall)
	Register("pets select", cmdPetsSelect)
	Register("pets show", cmdPetsShow)
	Register("pets off", cmdPetsOff)
	Register("pets scale", cmdPetsScale)
	Register("pets remove", cmdPetsRemove)
	Register("pets doctor", cmdPetsDoctor)
}

// Test seams for `pets show`: whether stdout is a terminal, and the frame sleep.
var (
	petsStdoutIsTTY = func(w io.Writer) bool {
		f, ok := w.(*os.File)
		return ok && term.IsTerminal(int(f.Fd()))
	}
	petsSleep = time.Sleep
)

func cmdPetsHelp(c *Ctx) int {
	root, err := Root()
	if err != nil {
		fmt.Fprintln(c.Stderr, "hermes: internal error:", err)
		return 1
	}
	for _, a := range root.Actions {
		if a.Kind == "_SubParsersAction" {
			if p := a.Subparser("pets"); p != nil {
				io.WriteString(c.Stdout, p.FormatHelp())
				return 0
			}
		}
	}
	return 1
}

// petConfig is _pet_config(): display.pet from load_config(), {} when not a mapping.
func petConfig() *pyval.Map {
	cfg, err := config.Load(home.ConfigPath())
	if err != nil {
		return pyval.NewMap()
	}
	if d, ok := cfg.M["display"].(*pyval.Map); ok {
		if p, ok := d.M["pet"].(*pyval.Map); ok {
			return p
		}
	}
	return pyval.NewMap()
}

func petGet(m *pyval.Map, k string, def any) any {
	if v, ok := m.M[k]; ok {
		return v
	}
	return def
}

func petEnabled(cfg *pyval.Map) bool { return plugins.IsTruthyValue(cfg.M["enabled"], false) }

func hasActivePet() bool {
	cfg := petConfig()
	return petEnabled(cfg) && !petFalsy(cfg.M["slug"])
}

func petFalsy(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case bool:
		return !x
	case int64:
		return x == 0
	case *big.Int:
		return x.Sign() == 0
	case float64:
		return x == 0
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case *pyval.Map:
		return len(x.Keys) == 0
	}
	return false
}

// updatePetConfig is _update_pet_config without when_slug (the CLI never passes it).
func updatePetConfig(kv ...any) error {
	path := home.ConfigPath()
	cfg, err := config.LoadForSave(path)
	if err != nil {
		return err
	}
	display, ok := cfg.M["display"].(*pyval.Map)
	if !ok {
		display = pyval.NewMap()
		cfg.Set("display", display)
	}
	pet, ok := display.M["pet"].(*pyval.Map)
	if !ok {
		pet = pyval.NewMap()
		display.Set("pet", pet)
	}
	for i := 0; i+1 < len(kv); i += 2 {
		pet.Set(kv[i].(string), kv[i+1])
	}
	return config.SaveConfig(path, cfg)
}

func setActivePet(slug string) error { return updatePetConfig("slug", slug, "enabled", true) }

// SetPetScale is set_pet_scale: clamp and write display.pet.scale. err is set (and nothing written)
// only when value is not a number.
func SetPetScale(value any) (float64, string) {
	var f float64
	switch x := value.(type) {
	case float64:
		f = x
	case int:
		f = float64(x)
	case int64:
		f = float64(x)
	case string:
		var ok bool
		f, ok = pyFloatStr(x)
		if !ok {
			return 0, "not a number: " + pyval.Repr(x) + " — try a value like 0.5"
		}
	default:
		f2, err := pyFloatAny(value)
		if err != nil {
			return 0, "not a number: " + pyval.Repr(value) + " — try a value like 0.5"
		}
		f = f2
	}
	scale := pets.ClampScale(f)
	if err := updatePetConfig("scale", scale); err != nil {
		return 0, err.Error()
	}
	return scale, ""
}

// TogglePetDisplay is toggle_pet_display: flip display.pet.enabled. Returns (enabled, name, err).
func TogglePetDisplay() (bool, string, string) {
	cfg := petConfig()
	pet := pets.ResolveActive(petTruthyStr(cfg.M["slug"]))
	if petEnabled(cfg) {
		_ = updatePetConfig("enabled", false)
		name := ""
		if pet != nil {
			name = pet.DisplayName
		}
		return false, name, ""
	}
	if pet == nil {
		all := pets.Installed()
		if len(all) == 0 {
			return false, "", "no pets installed — /pet list to browse, or /pet <slug> to adopt"
		}
		pet = all[0]
		_ = setActivePet(pet.Slug)
	} else {
		_ = updatePetConfig("enabled", true)
	}
	return true, pet.DisplayName, ""
}

// HasActivePet is _has_active_pet.
func HasActivePet() bool { return hasActivePet() }


func cmdPetsList(c *Ctx) int {
	if boolArg(c, "installed") {
		all := pets.Installed()
		if len(all) == 0 {
			fmt.Fprintln(c.Stdout, "No pets installed. Try: hermes pets install boba")
			return 0
		}
		fmt.Fprintf(c.Stdout, "Installed pets (%d):\n", len(all))
		for _, p := range all {
			fmt.Fprintf(c.Stdout, "  %s %s\n", pyLJust(p.Slug, 24), p.DisplayName)
		}
		return 0
	}
	entries, err := pets.FetchManifest(pets.DefaultManifestTimeout)
	if err != nil {
		fmt.Fprintf(c.Stderr, "✗ %s\n", err)
		return 1
	}
	query := strings.ToLower(strings.TrimSpace(strArg(c, "query")))
	if query != "" {
		var kept []pets.ManifestEntry
		for _, e := range entries {
			if strings.Contains(strings.ToLower(e.Slug), query) || strings.Contains(strings.ToLower(e.DisplayName), query) {
				kept = append(kept, e)
			}
		}
		entries = kept
	}
	limit := intArg(c, "limit", 40)
	shown := entries
	if limit > 0 && len(entries) > limit {
		shown = entries[:limit]
	}
	installed := map[string]bool{}
	for _, p := range pets.Installed() {
		installed[p.Slug] = true
	}
	matching := ""
	if query != "" {
		matching = " matching " + pyval.Repr(query)
	}
	fmt.Fprintf(c.Stdout, "petdex gallery — %d pet(s)%s:\n", len(entries), matching)
	for _, e := range shown {
		mark := " "
		if installed[e.Slug] {
			mark = "✓"
		}
		fmt.Fprintf(c.Stdout, "  %s %s %s  (%s)\n", mark, pyLJust(e.Slug, 28), e.DisplayName, e.Kind)
	}
	if limit != 0 && len(entries) > limit {
		fmt.Fprintf(c.Stdout, "  … %d more (use --limit 0 or --query to filter)\n", len(entries)-limit)
	}
	fmt.Fprintln(c.Stdout, "\nInstall one with: hermes pets install <slug>")
	return 0
}

func cmdPetsInstall(c *Ctx) int {
	slug := strings.TrimSpace(strArg(c, "slug"))
	pet, err := pets.Install(slug, boolArg(c, "force"))
	if err != nil {
		fmt.Fprintf(c.Stderr, "✗ install failed: %s\n", err)
		return 1
	}
	fmt.Fprintf(c.Stdout, "✓ installed %s → %s\n", pet.DisplayName, pet.Directory)
	if boolArg(c, "select") || !hasActivePet() {
		if err := setActivePet(slug); err != nil {
			fmt.Fprintf(c.Stderr, "Error: %v\n", err)
			return 1
		}
		fmt.Fprintf(c.Stdout, "✓ %s is now the active pet (display.pet.slug=%s, enabled)\n", pet.DisplayName, slug)
	} else {
		fmt.Fprintf(c.Stdout, "  Make it active with: hermes pets select %s\n", slug)
	}
	return 0
}

func cmdPetsRemove(c *Ctx) int {
	slug := strings.TrimSpace(strArg(c, "slug"))
	if pets.Remove(slug) {
		fmt.Fprintf(c.Stdout, "✓ removed %s\n", slug)
		return 0
	}
	fmt.Fprintf(c.Stderr, "✗ '%s' is not installed\n", slug)
	return 1
}

var pyIntLiteral = regexp.MustCompile(`^[+-]?[0-9]+(_[0-9]+)*$`)

// interactivePick is _interactive_pick: a numbered picker read from stdin via input().
func interactivePick(c *Ctx, all []*pets.InstalledPet) string {
	fmt.Fprintln(c.Stdout, "Installed pets:")
	for i, p := range all {
		fmt.Fprintf(c.Stdout, "  %d. %s %s\n", i+1, pyLJust(p.Slug, 24), p.DisplayName)
	}
	io.WriteString(c.Stdout, "Select a pet [1]: ")
	line, err := bufio.NewReader(c.Stdin).ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(c.Stderr, "✗ cancelled")
		return ""
	}
	s := strings.TrimSpace(strings.TrimSuffix(line, "\n"))
	if s == "" {
		s = "1"
	}
	if !pyIntLiteral.MatchString(s) {
		fmt.Fprintln(c.Stderr, "✗ cancelled")
		return ""
	}
	n, err := strconv.ParseInt(strings.ReplaceAll(s, "_", ""), 10, 64)
	idx := n - 1
	if err == nil && idx >= 0 && idx < int64(len(all)) {
		return all[idx].Slug
	}
	fmt.Fprintln(c.Stderr, "✗ invalid selection")
	return ""
}

func cmdPetsSelect(c *Ctx) int {
	slug := strings.TrimSpace(strArg(c, "slug"))
	if slug == "" {
		all := pets.Installed()
		if len(all) == 0 {
			fmt.Fprintln(c.Stderr, "✗ no pets installed — run: hermes pets install boba")
			return 1
		}
		if slug = interactivePick(c, all); slug == "" {
			return 1
		}
	}
	pet := pets.LoadPet(slug)
	if pet == nil || !pet.Exists() {
		fmt.Fprintf(c.Stderr, "✗ '%s' is not installed — run: hermes pets install %s\n", slug, slug)
		return 1
	}
	if err := setActivePet(slug); err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	fmt.Fprintf(c.Stdout, "✓ active pet set to %s (display.pet.slug=%s, enabled)\n", pet.DisplayName, slug)
	return 0
}

func cmdPetsOff(c *Ctx) int {
	if err := updatePetConfig("enabled", false); err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	fmt.Fprintln(c.Stdout, "✓ pet disabled (display.pet.enabled=false)")
	return 0
}

var pyFloatLiteral = regexp.MustCompile(`(?i)^[+-]?(([0-9](_?[0-9])*)?\.?[0-9](_?[0-9])*|[0-9](_?[0-9])*\.)(e[+-]?[0-9](_?[0-9])*)?$`)
var pyFloatSpecial = regexp.MustCompile(`(?i)^[+-]?(inf|infinity|nan)$`)

// pyFloatStr is Python float(str); ok=false where Python raises ValueError.
func pyFloatStr(s string) (float64, bool) {
	t := strings.TrimSpace(s)
	if pyFloatSpecial.MatchString(t) {
		neg := strings.HasPrefix(t, "-")
		if strings.Contains(strings.ToLower(t), "nan") {
			return math.NaN(), true
		}
		if neg {
			return math.Inf(-1), true
		}
		return math.Inf(1), true
	}
	if !pyFloatLiteral.MatchString(t) {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.ReplaceAll(t, "_", ""), 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return f, true // Python float() also overflows to ±inf / underflows to 0
		}
		return 0, false
	}
	return f, true
}

// pyFloatAny is Python float(v) for config values.
func pyFloatAny(v any) (float64, error) {
	switch x := v.(type) {
	case float64:
		return x, nil
	case int64:
		return float64(x), nil
	case *big.Int:
		f, _ := new(big.Float).SetInt(x).Float64()
		return f, nil
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	case string:
		if f, ok := pyFloatStr(x); ok {
			return f, nil
		}
		return 0, fmt.Errorf("ValueError: could not convert string to float: %s", pyval.Repr(x))
	}
	return 0, fmt.Errorf("TypeError: float() argument must be a string or a real number, not '%s'", pyTypeName(v))
}

// pyIntAny is Python int(v) for config values.
func pyIntAny(v any) (int, error) {
	switch x := v.(type) {
	case int64:
		return int(x), nil
	case float64:
		if math.IsInf(x, 0) || math.IsNaN(x) {
			return 0, fmt.Errorf("ValueError: cannot convert float %s to integer", pyval.FloatRepr(x))
		}
		return int(x), nil
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	case string:
		t := strings.TrimSpace(x)
		if pyIntLiteral.MatchString(t) {
			n, err := strconv.Atoi(strings.ReplaceAll(t, "_", ""))
			if err == nil {
				return n, nil
			}
		}
		return 0, fmt.Errorf("ValueError: invalid literal for int() with base 10: %s", pyval.Repr(x))
	}
	return 0, fmt.Errorf("TypeError: int() argument must be a string, a bytes-like object or a real number, not '%s'", pyTypeName(v))
}

// pyFormatG is format(x, "g").
func pyFormatG(x float64) string {
	switch {
	case math.IsNaN(x):
		return "nan"
	case math.IsInf(x, 1):
		return "inf"
	case math.IsInf(x, -1):
		return "-inf"
	}
	return strconv.FormatFloat(x, 'g', 6, 64)
}

func cmdPetsScale(c *Ctx) int {
	scale, errMsg := SetPetScale(strArg(c, "factor"))
	if errMsg != "" {
		fmt.Fprintf(c.Stderr, "✗ %s\n", errMsg)
		return 1
	}
	fmt.Fprintf(c.Stdout, "✓ pet scale set to %s (display.pet.scale)\n", pyFormatG(scale))
	return 0
}

// cmdPetsShow is _cmd_show: animate the active (or named) pet; Ctrl+C stops.
func cmdPetsShow(c *Ctx) int {
	cfg := petConfig()
	slug := strings.TrimSpace(strArg(c, "slug"))
	if slug == "" {
		slug = petTruthyStr(cfg.M["slug"])
	}
	pet := pets.ResolveActive(slug)
	if pet == nil {
		fmt.Fprintln(c.Stderr, "✗ no pet to show — run: hermes pets install boba")
		return 1
	}
	modeCfg := strArg(c, "mode")
	if modeCfg == "" {
		modeCfg = petTruthyStr(petGet(cfg, "render_mode", "auto"))
		if modeCfg == "" {
			modeCfg = "auto"
		}
	}
	scaleV := c.Args["scale"]
	if petFalsy(scaleV) {
		scaleV = petGet(cfg, "scale", pets.DefaultScale)
		if petFalsy(scaleV) {
			scaleV = pets.DefaultScale
		}
	}
	scale, err := pyFloatAny(scaleV)
	if err != nil {
		fmt.Fprintln(c.Stderr, err)
		return 1
	}
	ucols := 0
	if uc := petGet(cfg, "unicode_cols", int64(0)); !petFalsy(uc) {
		n, err := pyIntAny(uc)
		if err != nil {
			fmt.Fprintln(c.Stderr, err)
			return 1
		}
		ucols = n
	}
	cols := pets.ResolveCols(scale, ucols)
	mode := pets.ResolveMode(modeCfg, petsStdoutIsTTY(c.Stdout), os.Getenv)
	r := pets.NewRenderer(pet.Spritesheet, mode, scale, cols)
	if r.Mode == "off" || !isRegular(pet.Spritesheet) {
		fmt.Fprintf(c.Stderr, "✗ cannot render here (no TTY / graphics disabled). Effective mode: %s.\n", r.Mode)
		return 1
	}
	var states []string
	if req := strings.ToLower(strings.TrimSpace(strArg(c, "state"))); req != "" {
		states = []string{req}
	} else if boolArg(c, "cycle") {
		states = []string{"idle", "failed", "waiting", "review"} // STATE_ROWS ∩ PetState, in row order
	} else {
		states = []string{"idle"}
	}
	isUnicode := r.Mode == "unicode"
	frameDelay := math.Max(0.05, (pets.LoopMS/1000.0)/float64(max(1, r.FrameCount(states[0]))))
	termCols := argparse.TerminalColumns()
	spriteCols := cols
	if !isUnicode {
		spriteCols = max(1, int(float64(pets.FrameW)*r.Scale)/8)
	}
	indent := strings.Repeat(" ", max(0, termCols-spriteCols-1))

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	interrupted := func() bool {
		select {
		case <-sig:
			return true
		default:
			return false
		}
	}
	out := c.Stdout
	io.WriteString(out, "\x1b[?25l")
	defer io.WriteString(out, "\x1b[?25h\x1b[0m\n")
	fmt.Fprintf(out, "%s — mode=%s  (Ctrl+C to stop)\n", pet.DisplayName, r.Mode)
	prevLines := 0
	loops := 0
	for {
		for _, state := range states {
			for i := 0; i < max(1, r.FrameCount(state)); i++ {
				if interrupted() {
					return 0
				}
				encoded := r.Frame(state, i)
				if isUnicode {
					if indent != "" {
						lines := strings.Split(encoded, "\n")
						for k := range lines {
							lines[k] = indent + lines[k]
						}
						encoded = strings.Join(lines, "\n")
					}
					if prevLines > 0 {
						fmt.Fprintf(out, "\x1b[%dF", prevLines)
					}
					io.WriteString(out, encoded+"\x1b[0m\n")
					prevLines = strings.Count(encoded, "\n") + 1
				} else {
					io.WriteString(out, "\x1b[2J\x1b[3J\x1b[H")
					fmt.Fprintf(out, "%s [%s]\n", pet.DisplayName, state)
					io.WriteString(out, indent+encoded+"\n")
				}
				petsSleep(time.Duration(frameDelay * float64(time.Second)))
			}
		}
		loops++
		if boolArg(c, "once") && loops >= len(states) {
			return 0
		}
	}
}

func isRegular(p string) bool { st, err := os.Stat(p); return err == nil && st.Mode().IsRegular() }

// petTruthyStr is Python str(v or "").
func petTruthyStr(v any) string {
	if petFalsy(v) {
		return ""
	}
	return pyval.Str(v)
}

func cmdPetsDoctor(c *Ctx) int {
	cfg := petConfig()
	enabled := petEnabled(cfg)
	configured := petTruthyStr(cfg.M["slug"])
	modeCfg := petTruthyStr(petGet(cfg, "render_mode", "auto"))
	if modeCfg == "" {
		modeCfg = "auto"
	}
	all := pets.Installed()
	active := pets.ResolveActive(configured)
	slugs := make([]string, len(all))
	for i, p := range all {
		slugs[i] = p.Slug
	}
	installed := strings.Join(slugs, ", ")
	if installed == "" {
		installed = "none"
	}
	w := c.Stdout
	fmt.Fprintln(w, "petdex doctor")
	fmt.Fprintf(w, "  pets dir:        %s\n", pets.Dir())
	fmt.Fprintf(w, "  installed:       %d (%s)\n", len(all), installed)
	fmt.Fprintf(w, "  display.pet.enabled:     %s\n", pyval.Str(enabled))
	fmt.Fprintf(w, "  display.pet.slug:        %s\n", orStr(configured, "(unset)"))
	activeSlug := "(none)"
	if active != nil {
		activeSlug = active.Slug
	}
	fmt.Fprintf(w, "  active (resolved):       %s\n", activeSlug)
	fmt.Fprintf(w, "  display.pet.render_mode: %s\n", modeCfg)
	fmt.Fprintf(w, "  detected graphics:       %s\n", pets.DetectTerminalGraphics(os.Getenv))
	fmt.Fprintf(w, "  effective mode (TTY):    %s\n", pets.ResolveMode(modeCfg, petsStdoutIsTTY(c.Stdout), os.Getenv))
	ok := true
	switch {
	case len(all) == 0:
		fmt.Fprintln(w, "  → no pets installed. Run: hermes pets install boba")
		ok = false
	case active == nil:
		fmt.Fprintln(w, "  → active pet unresolved. Run: hermes pets select <slug>")
		ok = false
	case !enabled:
		fmt.Fprintln(w, "  → pet display is disabled. Run: hermes pets select "+active.Slug)
	}
	// Sprite decoding is built in (official checks `import PIL` here).
	if ok && enabled {
		fmt.Fprintln(w, "  ✓ ready")
	} else {
		fmt.Fprintln(w, "  (run the suggestions above to finish setup)")
	}
	return 0
}

func orStr(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
