package cli

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() {
	Register("model", cmdModel)
	Register("fallback add", cmdFallbackAdd)
	Register("moa configure", cmdMoaConfigure)
	ModelSetup = cmdModel
}

type modelOption struct {
	slug, name, baseURL, apiMode string
	models                       []string
}

func (o *modelOption) addModel(id string) {
	if id = strings.TrimSpace(id); id != "" && !slices.Contains(o.models, id) {
		o.models = append(o.models, id)
	}
}

func (o *modelOption) merge(row *pyval.Map) {
	if row == nil {
		return
	}
	if o.name == "" {
		o.name = authString(row, "name")
	}
	if o.baseURL == "" {
		o.baseURL = normBaseURL(row.M["base_url"])
	}
	if o.apiMode == "" {
		o.apiMode = authString(row, "api_mode")
	}
	for _, key := range []string{"default", "model", "default_model"} {
		if value, ok := row.M[key].(string); ok {
			o.addModel(value)
		}
	}
	switch models := row.M["models"].(type) {
	case []any:
		for _, model := range models {
			switch item := model.(type) {
			case string:
				o.addModel(item)
			case *pyval.Map:
				o.addModel(authString(item, "id"))
			}
		}
	case *pyval.Map:
		for _, id := range models.Keys {
			o.addModel(id)
		}
	}
}

// This picker works offline. The primary route, user provider definitions,
// and fallbacks are the model inventory. An explicit provider/model can
// also be entered without querying a remote catalog or running a login.
func localModelOptions(cfg *pyval.Map) []*modelOption {
	index := map[string]*modelOption{}
	var options []*modelOption
	add := func(name string, row *pyval.Map) {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" || name == "auto" || name == "moa" {
			return
		}
		if index[name] == nil {
			index[name] = &modelOption{slug: name}
			options = append(options, index[name])
		}
		index[name].merge(row)
	}
	if main, ok := cfg.M["model"].(*pyval.Map); ok {
		add(authString(main, "provider"), main)
	}
	if providers, ok := cfg.M["providers"].(*pyval.Map); ok {
		for _, key := range providers.Keys {
			if row, ok := providers.M[key].(*pyval.Map); ok {
				add(key, row)
			}
		}
	}
	if defs, ok := cfg.M["custom_providers"].([]any); ok {
		for _, v := range defs {
			if row, ok := v.(*pyval.Map); ok {
				if name := strings.TrimSpace(authString(row, "name")); name != "" {
					add("custom:"+strings.ReplaceAll(name, " ", "-"), row)
				}
			}
		}
	}
	for _, entry := range FallbackChain(cfg) {
		add(authString(entry, "provider"), entry)
	}
	for _, o := range options {
		if o.name == "" {
			o.name = authCatalog.Providers[o.slug].Name
		}
		if o.name == "" {
			o.name = o.slug
		}
	}
	return options
}

func modelChoice(c *Ctx, title string, labels, values []string, selected int, manual bool) (string, bool) {
	for i, label := range labels {
		fmt.Fprintf(c.Stdout, "%d. %s\n", i+1, label)
	}
	prompt := title
	if len(values) > 0 {
		prompt += fmt.Sprintf(" [%d]", selected+1)
	}
	for {
		raw, ok := authInput(c, prompt+": ")
		if !ok || raw == "q" || raw == "cancel" {
			return "", false
		}
		if raw == "" && selected >= 0 && selected < len(values) {
			return values[selected], true
		}
		if i, err := strconv.Atoi(raw); err == nil {
			if i > 0 && i <= len(values) {
				return values[i-1], true
			}
		} else if raw != "" && (manual || slices.Contains(values, raw)) {
			return raw, true
		}
		fmt.Fprintln(c.Stdout, "Invalid choice.")
	}
}

func selectLocalModel(c *Ctx, options []*modelOption, current *pyval.Map, manual bool) *pyval.Map {
	var labels, names []string
	selected := 0
	for i, o := range options {
		labels = append(labels, fmt.Sprintf("%s  (%s)", o.name, o.slug))
		names = append(names, o.slug)
		if o.slug == authString(current, "provider") {
			selected = i
		}
	}
	if len(names) == 0 && !manual {
		return nil
	}
	title := "Select provider"
	if manual {
		if len(names) == 0 {
			fmt.Fprintln(c.Stdout, "Known providers: "+strings.Join(authCatalog.Listed, ", "))
		}
		title += " (enter a number or provider name, q to cancel)"
	}
	name, ok := modelChoice(c, title, labels, names, selected, manual)
	if !ok {
		return nil
	}
	var o *modelOption
	if idx := slices.Index(names, name); idx >= 0 {
		o = options[idx]
	} else {
		name = authProviderName(name)
		if _, ok := authCatalog.Providers[name]; !ok && name != "custom" {
			fmt.Fprintf(c.Stderr, "Unknown provider: %s\n", name)
			return nil
		}
		o = &modelOption{slug: name}
	}
	if o.slug == "custom" && o.baseURL == "" {
		base, ok := authInput(c, "Base URL: ")
		if !ok || base == "" {
			return nil
		}
		o.baseURL = normBaseURL(base)
	}
	selected = max(0, slices.Index(o.models, authString(current, "model")))
	title = "Select model for " + name
	if manual {
		title += " (enter a number or model ID)"
	}
	model, ok := modelChoice(c, title, o.models, o.models, selected, manual)
	if !ok {
		return nil
	}
	row := pyval.NewMap()
	row.Set("provider", name)
	row.Set("model", model)
	if manual {
		if o.baseURL != "" {
			row.Set("base_url", o.baseURL)
		}
		if o.apiMode != "" {
			row.Set("api_mode", o.apiMode)
		}
	}
	return row
}

func cmdModel(c *Ctx) int {
	if !interactive(c) {
		fmt.Fprint(c.Stderr, modelRequiresTTY)
		return 1
	}
	cfg, err := config.LoadUser(home.ConfigPath())
	if err != nil {
		return authFailure(c, err)
	}
	main, _ := cfg.M["model"].(*pyval.Map)
	next := selectLocalModel(c, localModelOptions(cfg), main, true)
	if next == nil {
		return 1
	}
	if main == nil {
		main = pyval.NewMap()
	}
	// Never carry the previous provider's inline credentials or endpoint
	// across a switch. Per-provider credentials remain in their own store.
	if authString(main, "provider") != authString(next, "provider") || normBaseURL(main.M["base_url"]) != normBaseURL(next.M["base_url"]) {
		for _, key := range []string{"api_key", "api", "key_env", "base_url", "api_mode", "headers", "extra_headers"} {
			main.Delete(key)
		}
	}
	main.Delete("model")
	main.Set("provider", next.M["provider"])
	main.Set("default", next.M["model"])
	for _, k := range []string{"base_url", "api_mode"} {
		if v, ok := next.Get(k); ok {
			main.Set(k, v)
		}
	}
	if err := home.EnsureSkeleton(); err != nil {
		return authFailure(c, err)
	}
	if err := config.WriteConfigKeys(home.ConfigPath(), config.KV{Key: "model", Value: main}); err != nil {
		return authFailure(c, err)
	}
	fmt.Fprintf(c.Stdout, "Selected model: %s (via %s)\n", next.M["model"], next.M["provider"])
	return 0
}

func sameFallbackDeployment(a, b *pyval.Map) bool {
	if a == nil || b == nil {
		return false
	}
	model := authString(a, "model")
	if model == "" {
		model = authString(a, "default")
	}
	if model == "" || !strings.EqualFold(model, authString(b, "model")) {
		return false
	}
	first, second := provider.NormalizeProvider(authString(a, "provider")), provider.NormalizeProvider(authString(b, "provider"))
	x, y := strings.ToLower(normBaseURL(a.M["base_url"])), strings.ToLower(normBaseURL(b.M["base_url"]))
	if first == second && first != "" {
		return x == "" || y == "" || x == y
	}
	_, knownA := authCatalog.Providers[first]
	_, knownB := authCatalog.Providers[second]
	return x != "" && x == y && !(knownA && knownB)
}

func cmdFallbackAdd(c *Ctx) int {
	if !interactive(c) {
		fmt.Fprint(c.Stderr, strings.Replace(modelRequiresTTY, "hermes model", "hermes fallback add", 1))
		return 1
	}
	cfg, err := config.LoadUser(home.ConfigPath())
	if err != nil {
		return authFailure(c, err)
	}
	fmt.Fprint(c.Stdout, "\n  Adding a fallback provider.  The picker below is the same one used by\n  `hermes model` — select the provider + model you want as a fallback.\n\n")
	main, _ := cfg.M["model"].(*pyval.Map)
	// Pick into memory only. Neither model nor auth.active_provider is touched,
	// including when the selection is cancelled or the subsequent save fails.
	entry := selectLocalModel(c, localModelOptions(cfg), main, true)
	if entry == nil {
		fmt.Fprintln(c.Stdout, "\n  No fallback added.")
		return 0
	}
	cfg, err = config.LoadUser(home.ConfigPath())
	if err != nil {
		return authFailure(c, err)
	}
	main, _ = cfg.M["model"].(*pyval.Map)
	if sameFallbackDeployment(main, entry) {
		fmt.Fprintf(c.Stdout, "\n  Selected model matches the current primary (%s).\n  A provider cannot be a fallback for itself — no change.\n", formatFallbackEntry(entry))
		return 0
	}
	chain := FallbackChain(cfg)
	for _, old := range chain {
		if sameFallbackDeployment(old, entry) {
			fmt.Fprintf(c.Stdout, "\n  %s is already in the fallback chain — skipped.\n", formatFallbackEntry(entry))
			return 0
		}
	}
	chain = append(chain, entry)
	if err := writeFallbackChain(chain); err != nil {
		return authFailure(c, err)
	}
	fmt.Fprintf(c.Stdout, "\n  Added fallback: %s\n  Chain is now %s long.\n\n  Run `hermes fallback list` to view, or `hermes fallback remove` to delete.\n", formatFallbackEntry(entry), pyEntries(len(chain)))
	return 0
}

func cmdMoaConfigure(c *Ctx) int {
	cfg, err := config.LoadForSave(home.ConfigPath())
	if err != nil {
		return authFailure(c, err)
	}
	m := moaSection(cfg)
	name := strings.TrimSpace(strArg(c, "name"))
	if name == "" {
		name = authString(m, "default_preset")
	}
	presets := m.M["presets"].(*pyval.Map)
	current, _ := presets.M[name].(*pyval.Map)
	if current == nil {
		current = presets.M[authString(m, "default_preset")].(*pyval.Map)
	}
	fmt.Fprintf(c.Stdout, "Configure MoA preset: %s\nPick at least one reference model; choose Done when finished.\n", name)
	options := slices.DeleteFunc(localModelOptions(cfg), func(o *modelOption) bool { return len(o.models) == 0 })
	if len(options) == 0 {
		fmt.Fprintln(c.Stderr, "No configured model providers found. Run `hermes model` first.")
		return 1
	}
	old, _ := current.M["reference_models"].([]any)
	var refs []any
	for {
		var base *pyval.Map
		if len(refs) < len(old) {
			base, _ = old[len(refs)].(*pyval.Map)
		}
		row := selectLocalModel(c, options, base, false)
		if row == nil {
			return 1
		}
		row.Set("enabled", base == nil || base.M["enabled"] != false)
		refs = append(refs, row)
		choice, ok := modelChoice(c, "Add another reference model?", []string{"Add another", "Done"}, []string{"add", "done"}, 1, false)
		if !ok {
			return 1
		}
		if choice == "done" {
			break
		}
	}
	fmt.Fprintln(c.Stdout, "Configure aggregator model.\nThe aggregator is the acting model: it runs every tool-loop step, and almost all of the run's cost lands on its provider.")
	agg, _ := current.M["aggregator"].(*pyval.Map)
	agg = selectLocalModel(c, options, agg, false)
	if agg == nil {
		return 1
	}
	preset := pyval.NewMap()
	for _, key := range current.Keys {
		preset.Set(key, current.M[key])
	}
	preset.Set("reference_models", refs)
	preset.Set("aggregator", agg)
	presets.Set(name, preset)
	if notice := moaProviderMismatch(cfg, agg); notice != "" {
		fmt.Fprintln(c.Stdout, notice)
	}
	cfg.Set("moa", config.NormalizeMoaConfig(m))
	if err := config.SaveConfig(home.ConfigPath(), cfg); err != nil {
		return authFailure(c, err)
	}
	fmt.Fprintln(c.Stdout, "Saved MoA preset: "+name)
	printMoaConfig(c, cfg)
	return 0
}
