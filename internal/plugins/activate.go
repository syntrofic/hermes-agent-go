package plugins

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// EvictionRecord is official pm.plugins_state.RECORD: plugins.<RECORD> maps each plugin an update
// disabled to {enabled, reason}.
const EvictionRecord = "disabled_by_update"

// Selection is the plugins.enabled / plugins.disabled pair a home's config.yaml declares
// (official pm.plugins_state.read_home_selection), plus the eviction record.
type Selection struct {
	Enabled  map[string]struct{}
	Disabled map[string]struct{}
	Record   map[string]any
}

// ReadSelection reads home/config.yaml's plugin selection (empty when the file is missing).
func ReadSelection(home string) (Selection, error) {
	sel := Selection{Enabled: map[string]struct{}{}, Disabled: map[string]struct{}{}}
	user, err := config.LoadUser(filepath.Join(home, "config.yaml"))
	if err != nil {
		return sel, err
	}
	sel.Enabled = NameSet(user, "plugins", "enabled")
	sel.Disabled = NameSet(user, "plugins", "disabled")
	if p, ok := user.M["plugins"].(*pyval.Map); ok {
		if r, ok := p.M[EvictionRecord].(*pyval.Map); ok {
			sel.Record = map[string]any{}
			for _, k := range r.Keys {
				sel.Record[k] = r.M[k]
			}
		}
	}
	return sel, nil
}

// WriteSelection is official pm.publication.PluginSelection._render + publish for this home:
// config.yaml with plugins.enabled / plugins.disabled replaced by the sorted sets and the
// eviction record settled for *settled* (settle_record), every other key kept by the ruamel
// round-trip merge, written atomically through a mkstemp file (mode 0600).
func WriteSelection(home string, enabled, disabled map[string]struct{}, settled []string) error {
	path := filepath.Join(home, "config.yaml")
	src, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	var doc *pyval.Map
	if len(strings.TrimSpace(strings.TrimPrefix(string(src), "\ufeff"))) > 0 {
		v, err := pyval.FromYAML(src)
		if err != nil {
			return err
		}
		if v != nil {
			m, ok := v.(*pyval.Map)
			if !ok {
				return errors.New("configuration must be a mapping: " + path)
			}
			doc = m
		}
	}
	if doc == nil {
		doc = pyval.NewMap()
	}
	plugins, ok := doc.M["plugins"].(*pyval.Map)
	if !ok {
		if _, present := doc.M["plugins"]; present && doc.M["plugins"] != nil {
			return errors.New("plugins must be a mapping in " + path)
		}
		plugins = pyval.NewMap()
		doc.Set("plugins", plugins)
	}
	plugins.Set("enabled", sortedAny(enabled))
	plugins.Set("disabled", sortedAny(disabled))
	settleRecord(plugins, settled)
	out, err := config.RoundTripMergeFresh(src, doc, "plugins.enabled", "plugins.disabled")
	if err != nil {
		return err
	}
	return durableWrite(path, out)
}

func sortedAny(set map[string]struct{}) []any {
	names := SortedNameSet(set)
	out := make([]any, len(names))
	for i, n := range names {
		out[i] = n
	}
	return out
}

// settleRecord is official pm.plugin_eviction.settle_record + _prune_record.
func settleRecord(plugins *pyval.Map, settled []string) {
	rec, ok := plugins.M[EvictionRecord].(*pyval.Map)
	if !ok {
		plugins.Delete(EvictionRecord)
		return
	}
	for _, n := range settled {
		rec.Delete(n)
	}
	disabled := map[string]bool{}
	if l, ok := plugins.M["disabled"].([]any); ok {
		for _, v := range l {
			if s, ok := v.(string); ok {
				disabled[s] = true
			}
		}
	}
	for _, k := range append([]string(nil), rec.Keys...) {
		if !disabled[k] {
			rec.Delete(k)
		}
	}
	if len(rec.Keys) == 0 {
		plugins.Delete(EvictionRecord)
	}
}

// durableWrite is official pm.filesystem.durable_write_bytes: mkstemp (0600) in the target
// directory, fsync, rename over the target, fsync the directory.
func durableWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".publish-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}

// AliasesFor is official _plugin_aliases: the key's bare leaf, plugin_identity(key) and the
// manifest name of every discovered entry with that key.
func AliasesFor(key string, entries []Entry) map[string]struct{} {
	out := PluginAliases(key, "")
	for _, e := range entries {
		if e.Key == key && e.Name != "" {
			out[e.Name] = struct{}{}
		}
	}
	return out
}

// Activate is official _activate_key: persist canonical key into plugins.enabled (enable) or
// plugins.disabled, purging its aliases from the opposing list. Returns false (nothing written)
// when the lists already say so; a disable still writes while an update's eviction record names
// the plugin, so later updates stop retrying it.
func Activate(home, key string, enable bool) (bool, error) {
	sel, err := ReadSelection(home)
	if err != nil {
		return false, err
	}
	aliases := AliasesFor(key, DiscoverAll(home))
	target, other := sel.Enabled, sel.Disabled
	if !enable {
		target, other = sel.Disabled, sel.Enabled
	}
	_, inTarget := target[key]
	if inTarget && !intersects(aliases, other) && !(!enable && disabledByUpdate(sel, key, aliases)) {
		return false, nil
	}
	ApplyActivation(sel.Enabled, sel.Disabled, key, aliases, enable)
	settled := append([]string{key}, SortedNameSet(aliases)...)
	return true, WriteSelection(home, sel.Enabled, sel.Disabled, settled)
}

func disabledByUpdate(sel Selection, key string, aliases map[string]struct{}) bool {
	if sel.Record == nil {
		return false
	}
	if _, ok := sel.Record[key]; ok {
		return true
	}
	for a := range aliases {
		if _, ok := sel.Record[a]; ok {
			return true
		}
	}
	return false
}

// SetEntryFlag is official _set_plugin_entry_flag: plugins.entries.<id>.<key> = value through
// load_config/save_config.
func SetEntryFlag(home, pluginID, key string, value bool) error {
	path := filepath.Join(home, "config.yaml")
	cfg, err := config.LoadForSave(path)
	if err != nil {
		return err
	}
	entry := childMap(childMap(childMap(cfg, "plugins"), "entries"), pluginID)
	entry.Set(key, value)
	return config.SaveConfig(path, cfg)
}

func childMap(m *pyval.Map, key string) *pyval.Map {
	if c, ok := m.M[key].(*pyval.Map); ok {
		return c
	}
	c := pyval.NewMap()
	m.Set(key, c)
	return c
}
