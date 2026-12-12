// Package toolsets ports official tools/toolsets.py platform resolution (`_get_platform_tools`,
// `_save_platform_tools`, `toolsets_partially_stripped`) over tables dumped from v0.23.6 by
// scripts/dump_toolsets.py (data.json: static TOOLSETS plus the registry view a fresh CLI process
// sees, i.e. the bundled a2a plugin toolset and the bundled plugin platforms).
package toolsets

import (
	_ "embed"
	"encoding/json"
	"os"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

//go:embed data.json
var dataJSON []byte

type tsDef struct {
	Tools     []string `json:"tools"`
	Includes  []string `json:"includes"`
	Posture   bool     `json:"posture"`
	Platforms []string `json:"platforms"`
}

// Data is the official table dump.
var Data struct {
	CoreTools    []string         `json:"core_tools"`
	Toolsets     map[string]tsDef `json:"toolsets"`
	ToolsetOrder []string         `json:"toolset_order"`
	Retired      map[string]tsDef `json:"retired"`
	Platforms    map[string]struct {
		Label          string `json:"label"`
		DefaultToolset string `json:"default_toolset"`
	} `json:"platforms"`
	PlatformOrder          []string            `json:"platform_order"`
	Configurable           [][3]string         `json:"configurable"`
	DefaultOff             []string            `json:"default_off"`
	RecentlyShipped        []string            `json:"recently_shipped"`
	Restrictions           map[string][]string `json:"restrictions"`
	LegacyMap              map[string][]string `json:"legacy_map"`
	ConfigOnly             []string            `json:"config_only"`
	PluginToolsets         [][3]string         `json:"plugin_toolsets"`
	PluginKeys             []string            `json:"plugin_keys"`
	PluginDefaultPlatforms map[string][]string `json:"plugin_default_platforms"`
	KnownPlatforms         []string            `json:"known_platforms"`
	Resolved               map[string][]string `json:"resolved"`
	ResolvedStatic         map[string][]string `json:"resolved_static"`
	Valid                  []string            `json:"valid"`
}

func init() {
	if err := json.Unmarshal(dataJSON, &Data); err != nil {
		panic(err)
	}
}

// Set is a string set.
type Set map[string]bool

func setOf(xs ...string) Set {
	s := Set{}
	for _, x := range xs {
		s[x] = true
	}
	return s
}

func (s Set) Sorted() []string {
	out := make([]string, 0, len(s))
	for k := range s {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (s Set) subsetOf(o Set) bool {
	for k := range s {
		if !o[k] {
			return false
		}
	}
	return true
}

func (s Set) union(o Set) Set {
	out := Set{}
	for k := range s {
		out[k] = true
	}
	for k := range o {
		out[k] = true
	}
	return out
}

func (s Set) minus(o Set) Set {
	out := Set{}
	for k := range s {
		if !o[k] {
			out[k] = true
		}
	}
	return out
}

// View is the plugin-dependent registry view for one config (bundled a2a plugin on unless disabled).
type View struct {
	// HasXAI isolates dashboard queries from the process profile.
	HasXAI   func() bool
	pluginOn bool
}

// a2aPluginKeys are the official names under which `plugins.disabled` turns the bundled a2a plugin off.
var a2aPluginKeys = map[string]bool{"a2a-platform": true, "platforms/a2a": true}

// NewView reads plugins.disabled from cfg.
func NewView(cfg *pyval.Map) *View {
	v := &View{pluginOn: true}
	if p, ok := cfg.M["plugins"].(*pyval.Map); ok {
		if l, ok := p.M["disabled"].([]any); ok {
			for _, x := range l {
				if a2aPluginKeys[pyval.Str(x)] {
					v.pluginOn = false
				}
			}
		}
	}
	return v
}

// PluginKeys is _get_plugin_toolset_keys().
func (v *View) PluginKeys() Set {
	if !v.pluginOn {
		return Set{}
	}
	return setOf(Data.PluginKeys...)
}

// PluginToolsets is get_plugin_toolsets() rows (key, label, description).
func (v *View) PluginToolsets() [][3]string {
	if !v.pluginOn {
		return nil
	}
	return Data.PluginToolsets
}

// KnownPlatforms is _known_tool_platforms().
func (v *View) KnownPlatforms() Set {
	s := setOf(Data.KnownPlatforms...)
	if !v.pluginOn {
		delete(s, "a2a")
	}
	return s
}

// Resolve is resolve_toolset(name) (registry view).
func (v *View) Resolve(name string) Set {
	if !v.pluginOn {
		if Data.PluginKeys != nil && setOf(Data.PluginKeys...)[name] {
			return Set{}
		}
		if name == "hermes-a2a" {
			return Set{}
		}
	}
	if name == "all" || name == "*" {
		out := Set{}
		for n := range v.allNames() {
			if d, ok := Data.Toolsets[n]; ok && d.Platforms != nil {
				continue
			}
			out = out.union(v.Resolve(n))
		}
		return out
	}
	return setOf(Data.Resolved[name]...)
}

// ResolveStatic is resolve_toolset(name, include_registry=False).
func ResolveStatic(name string) Set { return setOf(Data.ResolvedStatic[name]...) }

func (v *View) allNames() Set {
	s := Set{}
	for k := range Data.Toolsets {
		s[k] = true
	}
	for k := range v.PluginKeys() {
		s[k] = true
	}
	return s
}

// Validate is validate_toolset(name).
func (v *View) Validate(name string) bool {
	if name == "all" || name == "*" {
		return true
	}
	if !v.pluginOn && setOf(Data.PluginKeys...)[name] {
		return false
	}
	for _, x := range Data.Valid {
		if x == name {
			return true
		}
	}
	return false
}

func getToolset(name string) (tsDef, bool) {
	if d, ok := Data.Toolsets[name]; ok {
		return d, true
	}
	d, ok := Data.Retired[name]
	return d, ok
}

// bundleNonCoreTools is bundle_non_core_tools(name).
func (v *View) bundleNonCoreTools(name string) Set {
	core := setOf(Data.CoreTools...)
	d, ok := getToolset(name)
	if !ok {
		return v.Resolve(name).minus(core)
	}
	rm := setOf(d.Tools...)
	if setOf(Data.PluginKeys...)[name] {
		rm = v.Resolve(name)
	}
	for _, inc := range d.Includes {
		if id, ok := getToolset(inc); ok {
			for _, t := range id.Tools {
				rm[t] = true
			}
		}
	}
	return rm.minus(core)
}

// ApplySelection is _apply_toolset_selection(tools, names, quiet_mode=True, disable=…).
func (v *View) ApplySelection(tools Set, names []string, disable bool) {
	for _, name := range names {
		var resolved Set
		if v.Validate(name) {
			d, _ := getToolset(name)
			if disable && (strings.HasPrefix(name, "hermes-") || d.Posture) {
				resolved = v.bundleNonCoreTools(name)
			} else {
				resolved = v.Resolve(name)
			}
		} else if l, ok := Data.LegacyMap[name]; ok {
			resolved = setOf(l...)
		} else {
			continue
		}
		for t := range resolved {
			if disable {
				delete(tools, t)
			} else {
				tools[t] = true
			}
		}
	}
}

// AllowedForPlatform is toolset_allowed_for_platform.
func AllowedForPlatform(ts, platform string) bool {
	allowed, ok := Data.Restrictions[ts]
	if !ok {
		return true
	}
	for _, p := range allowed {
		if p == platform {
			return true
		}
	}
	return false
}

// ConfigurableKeys is _configurable_keys().
func ConfigurableKeys() Set {
	s := Set{}
	for _, c := range Data.Configurable {
		s[c[0]] = true
	}
	return s
}

// PlatformDefaultToolset is _platform_default_toolset.
func PlatformDefaultToolset(platform string) string {
	if p, ok := Data.Platforms[platform]; ok {
		return p.DefaultToolset
	}
	return "hermes-" + platform
}

func platformDefaultKeys() Set {
	s := Set{}
	for _, p := range Data.Platforms {
		s[p.DefaultToolset] = true
	}
	for k := range Data.Retired {
		s[k] = true
	}
	return s
}

func resolvePreset(v *View, name string) Set {
	if d, ok := Data.Retired[name]; ok {
		return setOf(d.Tools...)
	}
	return v.Resolve(name)
}

func configurableSubsetOf(tools Set, platform string) Set {
	out := Set{}
	for _, c := range Data.Configurable {
		if !AllowedForPlatform(c[0], platform) {
			continue
		}
		ts := ResolveStatic(c[0])
		if len(ts) > 0 && ts.subsetOf(tools) {
			out[c[0]] = true
		}
	}
	return out
}

func defaultOffToolsets(platform string, explicit bool) Set {
	off := setOf(Data.DefaultOff...)
	if _, restricted := Data.Restrictions[platform]; off[platform] && !restricted {
		delete(off, platform)
	}
	if explicit {
		for ts := range off {
			for _, p := range Data.Restrictions[ts] {
				if p == platform {
					delete(off, ts)
				}
			}
		}
	}
	return off
}

func listOfStrings(v any) []string {
	l, _ := v.([]any)
	out := make([]string, 0, len(l))
	for _, x := range l {
		out = append(out, pyval.Str(x))
	}
	return out
}

func enableRecentlyShipped(v *View, enabled Set, cfg *pyval.Map, platform string) {
	declined := Set{}
	if kb, ok := cfg.M["known_builtin_toolsets"].(*pyval.Map); ok {
		if l, ok := kb.M[platform].([]any); ok {
			declined = setOf(listOfStrings(l)...)
		}
	}
	var composite Set
	for _, ts := range Data.RecentlyShipped {
		if enabled[ts] || declined[ts] || !AllowedForPlatform(ts, platform) {
			continue
		}
		tools := ResolveStatic(ts)
		if composite == nil {
			composite = v.Resolve(PlatformDefaultToolset(platform))
		}
		if len(tools) == 0 || !tools.subsetOf(composite) {
			continue
		}
		enabled[ts] = true
	}
}

func explicitToolsets(v *View, names []string, known Set, cfg *pyval.Map, platform string, explicit bool) Set {
	enabled := Set{}
	for _, ts := range names {
		if known[ts] && AllowedForPlatform(ts, platform) {
			enabled[ts] = true
		}
	}
	composite := Set{}
	for _, n := range names {
		if known[n] {
			continue
		}
		_, inT := Data.Toolsets[n]
		_, inR := Data.Retired[n]
		if inT || inR {
			composite = composite.union(resolvePreset(v, n))
		}
	}
	if len(composite) > 0 {
		enabled = enabled.union(configurableSubsetOf(composite, platform).minus(defaultOffToolsets(platform, explicit)))
	}
	enableRecentlyShipped(v, enabled, cfg, platform)
	return enabled
}

// xaiCredentialsPresent is the env/.env half of official _xai_credentials_present (the xAI OAuth
// auth-store probe is not ported).
func xaiCredentialsPresent() bool {
	if s, ok := os.LookupEnv("XAI_API_KEY"); ok {
		return strings.TrimSpace(s) != ""
	}
	if s, ok := dotenv.Get(home.EnvPath(), "XAI_API_KEY"); ok && strings.TrimSpace(s) != "" {
		return true
	}
	return false
}

func compositeToolsets(v *View, names []string, platform string, explicit bool) Set {
	all := Set{}
	for _, n := range names {
		all = all.union(resolvePreset(v, n))
	}
	enabled := configurableSubsetOf(all, platform)
	off := defaultOffToolsets(platform, explicit)
	hasXAI := v.HasXAI
	if hasXAI == nil {
		hasXAI = xaiCredentialsPresent
	}
	if AllowedForPlatform("x_search", platform) && hasXAI() {
		enabled["x_search"] = true
		delete(off, "x_search")
	}
	return enabled.minus(off)
}

func recoverPlatformNative(v *View, enabled Set, platform string, skip Set) {
	universe := v.Resolve(PlatformDefaultToolset(platform))
	confUniverse := Set{}
	for _, c := range Data.Configurable {
		confUniverse = confUniverse.union(v.Resolve(c[0]))
	}
	claimed := Set{}
	for ts := range enabled {
		claimed = claimed.union(v.Resolve(ts))
	}
	skip = skip.union(Set{})
	for k := range Data.Toolsets {
		if strings.HasPrefix(k, "hermes-") {
			skip[k] = true
		}
	}
	for _, k := range Data.DefaultOff {
		if k != platform {
			skip[k] = true
		}
	}
	for _, k := range Data.ToolsetOrder {
		d := Data.Toolsets[k]
		if skip[k] || len(d.Includes) > 0 || d.Posture {
			continue
		}
		ts := ResolveStatic(k)
		if len(ts) == 0 || !ts.subsetOf(universe) || ts.subsetOf(confUniverse) {
			continue
		}
		if !ts.subsetOf(claimed) {
			enabled[k] = true
			claimed = claimed.union(ts)
		}
	}
}

func enabledPluginToolsets(v *View, cfg *pyval.Map, platform string, names []string, keys Set) Set {
	known := Set{}
	if kp, ok := cfg.M["known_plugin_toolsets"].(*pyval.Map); ok {
		known = setOf(listOfStrings(kp.M[platform])...)
	}
	named := setOf(names...)
	off := setOf(Data.DefaultOff...)
	out := Set{}
	for p := range keys {
		inScope := true
		if plats, ok := Data.PluginDefaultPlatforms[p]; ok {
			inScope = setOf(plats...)[platform]
		}
		if named[p] || (!off[p] && !known[p] && inScope) {
			out[p] = true
		}
	}
	return out
}

func contextEngineActive(cfg *pyval.Map) bool {
	c, ok := cfg.M["context"].(*pyval.Map)
	if !ok {
		return false
	}
	e := c.M["engine"]
	name := "compressor"
	if e != nil && pyval.Str(e) != "" && e != false {
		if s, ok := e.(string); ok {
			name = s
		} else {
			name = pyval.Str(e)
		}
	}
	name = strings.ToLower(strings.TrimSpace(name))
	return name != "" && name != "compressor"
}

// ParsePlatformToolsetsValue is toolset_validation.parse_platform_toolsets_value: ok=false for None.
func ParsePlatformToolsetsValue(v any) ([]string, bool) {
	switch x := v.(type) {
	case []any:
		return listOfStrings(x), true
	case string:
		if strings.HasPrefix(strings.TrimSpace(x), "[") {
			if l, ok := pyval.LiteralEvalList(x); ok {
				return listOfStrings(l), true
			}
		}
	}
	return nil, false
}

// ParseConfigStringList is agent.skill_utils.parse_config_string_list.
func ParseConfigStringList(v any) []string {
	switch x := v.(type) {
	case string:
		if strings.HasPrefix(strings.TrimSpace(x), "[") {
			if l, ok := pyval.LiteralEvalList(x); ok {
				return listOfStrings(l)
			}
		}
		return []string{x}
	case []any:
		return listOfStrings(x)
	}
	return nil
}

func enabledMCPServerNames(cfg *pyval.Map) Set {
	out := Set{}
	ms, ok := cfg.M["mcp_servers"].(*pyval.Map)
	if !ok {
		return out
	}
	for _, name := range ms.Keys {
		sc, ok := ms.M[name].(*pyval.Map)
		if !ok {
			continue
		}
		en, hasEn := sc.M["enabled"]
		if !hasEn {
			en = true
		}
		if mcp.ParseBoolish(en, true) && !mcp.ParseBoolish(sc.M["disabled"], false) {
			out[name] = true
		}
	}
	return out
}

func mergeMCPServers(cfg *pyval.Map, names []string, passthrough Set, includeDefault bool) Set {
	enabled := enabledMCPServerNames(cfg)
	known := enabled.union(Set{})
	if ms, ok := cfg.M["mcp_servers"].(*pyval.Map); ok {
		for _, k := range ms.Keys {
			known[k] = true
		}
	}
	pt := Set{}
	for ts := range passthrough {
		if strings.HasPrefix(ts, "mcp-") && !known[ts] && known[ts[4:]] {
			pt[ts[4:]] = true
		} else {
			pt[ts] = true
		}
	}
	result := pt.minus(known)
	for _, n := range names {
		if n == "no_mcp" {
			delete(result, "no_mcp")
			return result
		}
	}
	explicit := Set{}
	anyKnown := false
	for k := range pt {
		if enabled[k] {
			explicit[k] = true
		}
		if known[k] {
			anyKnown = true
		}
	}
	if includeDefault && !anyKnown {
		return result.union(enabled)
	}
	return result.union(explicit)
}

// pruneStrippedByDisabled is _prune_toolsets_stripped_by_disabled.
func (v *View) pruneStrippedByDisabled(enabled Set, disabled []string) Set {
	remaining := enabled.minus(setOf(disabled...))
	resolved := map[string]Set{}
	surviving := Set{}
	for n := range remaining {
		r := Set{}
		if v.Validate(n) {
			r = v.Resolve(n)
		}
		resolved[n] = r
		surviving = surviving.union(r)
	}
	v.ApplySelection(surviving, disabled, true)
	out := Set{}
	for n, tools := range resolved {
		keep := len(tools) == 0
		for t := range tools {
			if surviving[t] {
				keep = true
				break
			}
		}
		if keep {
			out[n] = true
		}
	}
	return out
}

func disabledNames(cfg *pyval.Map) []string {
	agent, _ := cfg.M["agent"].(*pyval.Map)
	if agent == nil {
		return nil
	}
	var out []string
	for _, n := range ParseConfigStringList(agent.M["disabled_toolsets"]) {
		if s := strings.TrimSpace(n); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// PlatformTools is _get_platform_tools(config, platform, include_default_mcp_servers=…).
func (v *View) PlatformTools(cfg *pyval.Map, platform string, includeDefaultMCP bool) Set {
	var raw any
	if pt, ok := cfg.M["platform_toolsets"].(*pyval.Map); ok {
		raw = pt.M[platform]
	}
	names, explicit := ParsePlatformToolsetsValue(raw)
	if !explicit {
		names = []string{PlatformDefaultToolset(platform)}
	}
	var expanded []string
	for _, n := range names {
		if n == "hermes" {
			expanded = append(expanded, "hermes-cli", "hermes-api-server")
		} else {
			expanded = append(expanded, n)
		}
	}
	names = expanded

	confKeys := ConfigurableKeys()
	pluginKeys := v.PluginKeys()
	defKeys := platformDefaultKeys()
	known := confKeys.union(pluginKeys)

	var enabled Set
	anyKnown := false
	for _, n := range names {
		if known[n] {
			anyKnown = true
		}
	}
	if anyKnown {
		enabled = explicitToolsets(v, names, known, cfg, platform, explicit)
	} else {
		enabled = compositeToolsets(v, names, platform, explicit)
	}
	recoverPlatformNative(v, enabled, platform, confKeys.union(pluginKeys).union(defKeys))
	if len(pluginKeys) > 0 {
		enabled = enabled.union(enabledPluginToolsets(v, cfg, platform, names, pluginKeys))
	}
	emptyExplicit := explicit && len(names) == 0
	if contextEngineActive(cfg) && !emptyExplicit {
		enabled["context_engine"] = true
	}
	passthrough := Set{}
	for _, n := range names {
		if !known[n] && !defKeys[n] {
			passthrough[n] = true
		}
	}
	if !emptyExplicit {
		enabled = enabled.union(mergeMCPServers(cfg, names, passthrough, includeDefaultMCP))
	}
	if !explicit {
		for _, t := range listOfStrings(cfg.M["toolsets"]) {
			if t == "kanban" {
				enabled["kanban"] = true
			}
		}
	}
	if d := disabledNames(cfg); len(d) > 0 {
		enabled = v.pruneStrippedByDisabled(enabled, d)
	}
	return enabled
}

// EffectiveConfigurable is _get_effective_configurable_toolsets().
func (v *View) EffectiveConfigurable() [][3]string {
	out := append([][3]string{}, Data.Configurable...)
	seen := ConfigurableKeys()
	for _, p := range v.PluginToolsets() {
		if !seen[p[0]] {
			seen[p[0]] = true
			out = append(out, p)
		}
	}
	return out
}

func (v *View) disabledEntryTools(name string) Set {
	universe := Set{}
	v.ApplySelection(universe, []string{name}, false)
	kept := universe.union(Set{})
	v.ApplySelection(kept, []string{name}, true)
	return universe.minus(kept)
}

// Stripped is one toolsets_partially_stripped row.
type Stripped struct {
	Tools, By []string
	Hint      string
}

// PartiallyStripped is tools_config.toolsets_partially_stripped.
func (v *View) PartiallyStripped(cfg *pyval.Map, enabled Set) map[string]Stripped {
	disabled := disabledNames(cfg)
	out := map[string]Stripped{}
	for _, name := range enabled.Sorted() {
		tools := Set{}
		if v.Validate(name) {
			tools = v.Resolve(name)
		}
		by := map[string]Set{}
		for _, e := range disabled {
			kept := tools.union(Set{})
			v.ApplySelection(kept, []string{e}, true)
			if d := tools.minus(kept); len(d) > 0 {
				by[e] = d
			}
		}
		if len(by) == 0 {
			continue
		}
		entries := make([]string, 0, len(by))
		all := Set{}
		clears := true
		for e, d := range by {
			entries = append(entries, e)
			all = all.union(d)
		}
		sort.Strings(entries)
		for _, e := range entries {
			if !v.disabledEntryTools(e).subsetOf(tools) {
				clears = false
			}
		}
		hint := "remove " + strings.Join(entries, ", ") + " from agent.disabled_toolsets to restore"
		if clears {
			hint = "run `hermes tools enable " + name + "` to restore"
		}
		out[name] = Stripped{Tools: all.Sorted(), By: entries, Hint: hint}
	}
	return out
}

func section(cfg *pyval.Map, key string) *pyval.Map {
	if m, ok := cfg.M[key].(*pyval.Map); ok {
		return m
	}
	m := pyval.NewMap()
	cfg.Set(key, m)
	return m
}

// SavePlatformTools is _save_platform_tools minus the final save_config (callers save).
func (v *View) SavePlatformTools(cfg *pyval.Map, platform string, keys Set) {
	if _, ok := cfg.M["platform_toolsets"]; !ok {
		cfg.Set("platform_toolsets", pyval.NewMap())
	}
	sel := Set{}
	for k := range keys {
		if AllowedForPlatform(k, platform) {
			sel[k] = true
		}
	}
	pluginKeys := v.PluginKeys()
	drop := ConfigurableKeys().union(pluginKeys).union(platformDefaultKeys())
	drop["no_mcp"] = true
	var existing any
	if pt, ok := cfg.M["platform_toolsets"].(*pyval.Map); ok {
		existing = pt.M[platform]
	}
	preserved := Set{}
	if l, ok := ParsePlatformToolsetsValue(existing); ok {
		for _, e := range l {
			if !drop[e] {
				preserved[e] = true
			}
		}
	}
	pt, ok := cfg.M["platform_toolsets"].(*pyval.Map)
	if !ok {
		// official: config["platform_toolsets"][platform] = … on a present-but-null key raises; a
		// null section is replaced like _cfg_section would.
		pt = pyval.NewMap()
		cfg.Set("platform_toolsets", pt)
	}
	pt.Set(platform, toAny(sel.union(preserved).Sorted()))
	if len(pluginKeys) > 0 {
		section(cfg, "known_plugin_toolsets").Set(platform, toAny(pluginKeys.Sorted()))
	}
	section(cfg, "known_builtin_toolsets").Set(platform, toAny(ConfigurableKeys().Sorted()))
	agent, _ := cfg.M["agent"].(*pyval.Map)
	newly := sel.minus(preserved)
	if agent != nil && pyTruthy(agent.M["disabled_toolsets"]) && len(newly) > 0 {
		parsed := ParseConfigStringList(agent.M["disabled_toolsets"])
		covered := Set{}
		for ts := range newly {
			covered = covered.union(v.Resolve(ts))
		}
		var remaining []string
		for _, ts := range parsed {
			if newly[ts] {
				continue
			}
			if t := v.disabledEntryTools(ts); len(t) > 0 && t.subsetOf(covered) {
				continue
			}
			remaining = append(remaining, ts)
		}
		if strings.Join(remaining, "\x00") != strings.Join(parsed, "\x00") || len(remaining) != len(parsed) {
			agent.Set("disabled_toolsets", toAny(remaining))
		}
	}
}

func pyTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case *pyval.Map:
		return len(x.Keys) > 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	}
	return true
}

func toAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}
