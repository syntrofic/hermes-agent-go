package server

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official _schema_with_dynamic_provider_options typography: never mutate the
// frozen v0.23.6 CONFIG_SCHEMA; when the request-time option lists match the
// export snapshot, write the embedded official bytes unchanged so P10o
// typography stays byte-identical.
//
// Overlay is scoped to the resolved profile home (process HERMES_HOME for
// official current aliases). Discovery never falls back to a real user
// ~/.hermes, never follows a symlink out of the process profiles root, and
// does not create missing profile or plugin directories.
//
// Leftover this slice: opportunistic TTS/STT plugin registries, pip entry
// points, cwd project plugin scans, full AST memory-provider fallback, and
// live agent.terminal_env_registry after discover_plugins(). Official
// v0.23.6 CONFIG_SCHEMA has no stt.provider select-options, so official
// merge skips that key (this path does not invent the field).

var (
	officialTTSRuntimeBuiltins = map[string]bool{
		"edge": true, "elevenlabs": true, "openai": true, "minimax": true,
		"xai": true, "mistral": true, "gemini": true, "neutts": true,
		"kittentts": true, "piper": true, "deepinfra": true,
	}
	officialSTTRuntimeBuiltins = map[string]bool{
		"local": true, "local_command": true, "groq": true, "openai": true,
		"mistral": true, "xai": true, "elevenlabs": true, "deepinfra": true,
	}
	coreMemoryProviderSentinels = map[string]bool{
		"": true, "default": true, "builtin": true, "built-in": true, "none": true,
	}
)

var (
	officialSchemaOnce   sync.Once
	officialSchemaFields *pyval.Map
	officialSchemaOrder  any
	officialSchemaErr    error
)

func loadOfficialSchemaFields() (*pyval.Map, any, error) {
	officialSchemaOnce.Do(func() {
		v, err := pyval.FromJSON(officialConfigSchemaJSON)
		if err != nil {
			officialSchemaErr = err
			return
		}
		root, ok := v.(*pyval.Map)
		if !ok {
			officialSchemaErr = errOfficialSchemaShape
			return
		}
		fields, _ := root.Get("fields")
		fm, ok := fields.(*pyval.Map)
		if !ok {
			officialSchemaErr = errOfficialSchemaShape
			return
		}
		order, _ := root.Get("category_order")
		officialSchemaFields = fm
		officialSchemaOrder = order
	})
	return officialSchemaFields, officialSchemaOrder, officialSchemaErr
}

var errOfficialSchemaShape = errSchema("official config schema typography")

type schemaError string

func (e schemaError) Error() string { return string(e) }

func errSchema(s string) error { return schemaError(s) }

func schemaWithDynamicProviderOptions(scope dashboardScope) []byte {
	fields, order, err := loadOfficialSchemaFields()
	if err != nil || fields == nil {
		return officialConfigSchemaJSON
	}
	cfg, err := config.Load(filepath.Join(scope.Home, "config.yaml"))
	if err != nil {
		return officialConfigSchemaJSON
	}
	overlay := pyval.NewMap()
	merge := func(key string, options []string) {
		existing := schemaSelectOptions(fields, key)
		if existing == nil || !stringListEqual(existing, options) {
			if existing == nil {
				return
			}
			entry, _ := fields.Get(key)
			em, ok := entry.(*pyval.Map)
			if !ok {
				return
			}
			overlay.Set(key, shallowCopyField(em, options))
		}
	}

	for _, kind := range []string{"tts", "stt"} {
		key := kind + ".provider"
		existing := schemaSelectOptions(fields, key)
		if existing != nil {
			merge(key, customProviderOptions(kind, existing, cfg))
		}
	}
	if schemaSelectOptions(fields, "memory.provider") != nil {
		merge("memory.provider", memoryProviderSchemaOptions(fields, cfg, scope.Home))
	}
	if tb := schemaSelectOptions(fields, "terminal.backend"); tb != nil {
		pluginNames := pluginTerminalBackendNames(tb, scope.Home)
		if len(pluginNames) > 0 {
			merge("terminal.backend", append(append([]string{}, tb...), pluginNames...))
		}
	}

	if len(overlay.Keys) == 0 {
		return officialConfigSchemaJSON
	}
	merged := pyval.NewMap()
	for _, k := range fields.Keys {
		if v, ok := overlay.Get(k); ok {
			merged.Set(k, v)
			continue
		}
		merged.Set(k, fields.M[k])
	}
	body := pyval.NewMap()
	body.Set("fields", merged)
	body.Set("category_order", order)
	raw, err := compactJSON(body)
	if err != nil {
		return officialConfigSchemaJSON
	}
	return raw
}

func schemaSelectOptions(fields *pyval.Map, key string) []string {
	entry, ok := fields.Get(key)
	if !ok {
		return nil
	}
	em, ok := entry.(*pyval.Map)
	if !ok {
		return nil
	}
	raw, ok := em.Get("options")
	if !ok {
		return nil
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, v := range arr {
		s, ok := v.(string)
		if !ok {
			return nil
		}
		out = append(out, s)
	}
	return out
}

func shallowCopyField(field *pyval.Map, options []string) *pyval.Map {
	out := pyval.NewMap()
	for _, k := range field.Keys {
		out.Set(k, field.M[k])
	}
	arr := make([]any, len(options))
	for i, o := range options {
		arr[i] = o
	}
	out.Set("options", arr)
	return out
}

func stringListEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func customProviderOptions(kind string, builtinNames []string, cfg *pyval.Map) []string {
	names := append([]string{}, builtinNames...)
	seen := make(map[string]bool, len(names))
	for _, n := range names {
		seen[strings.ToLower(strings.TrimSpace(n))] = true
	}
	runtime := officialTTSRuntimeBuiltins
	if kind != "tts" {
		runtime = officialSTTRuntimeBuiltins
	}
	add := func(name any) {
		s, ok := name.(string)
		if !ok {
			return
		}
		stripped := strings.TrimSpace(s)
		if stripped == "" {
			return
		}
		key := strings.ToLower(stripped)
		if seen[key] {
			return
		}
		names = append(names, stripped)
		seen[key] = true
	}

	var section *pyval.Map
	if raw, ok := cfg.Get(kind); ok {
		section, _ = raw.(*pyval.Map)
	}
	if section == nil {
		section = pyval.NewMap()
	}
	var blocks []*pyval.Map
	if raw, ok := section.Get("providers"); ok {
		if m, ok := raw.(*pyval.Map); ok {
			blocks = append(blocks, m)
		}
	}
	legacy := pyval.NewMap()
	for _, k := range section.Keys {
		if k == "providers" {
			continue
		}
		legacy.Set(k, section.M[k])
	}
	blocks = append(blocks, legacy)
	for _, block := range blocks {
		for _, name := range block.Keys {
			if strings.ToLower(strings.TrimSpace(name)) != "" && !runtime[strings.ToLower(strings.TrimSpace(name))] &&
				isCommandProviderBlock(block.M[name]) {
				add(name)
			}
		}
	}
	add(cfgGet(cfg, kind, "provider"))
	return names
}

func isCommandProviderBlock(value any) bool {
	m, ok := value.(*pyval.Map)
	if !ok {
		return false
	}
	ptype := ""
	if raw, ok := m.Get("type"); ok && raw != nil {
		if s, ok := raw.(string); ok {
			ptype = strings.ToLower(strings.TrimSpace(s))
		} else {
			ptype = strings.ToLower(strings.TrimSpace(stringifyOfficial(raw)))
		}
	}
	if ptype != "" && ptype != "command" {
		return false
	}
	command, ok := m.Get("command")
	if !ok {
		return false
	}
	s, ok := command.(string)
	return ok && strings.TrimSpace(s) != ""
}

func stringifyOfficial(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		if x {
			return "True"
		}
		return "False"
	default:
		return ""
	}
}

func cfgGet(cfg *pyval.Map, keys ...string) any {
	if cfg == nil {
		return nil
	}
	var node any = cfg
	for _, key := range keys {
		m, ok := node.(*pyval.Map)
		if !ok {
			return nil
		}
		next, ok := m.Get(key)
		if !ok {
			return nil
		}
		node = next
	}
	return node
}

func memoryProviderSchemaOptions(fields *pyval.Map, cfg *pyval.Map, profileHome string) []string {
	options := append([]string{}, schemaSelectOptions(fields, "memory.provider")...)
	if len(options) == 0 {
		options = []string{""}
	}
	seen := make(map[string]bool, len(options))
	for _, n := range options {
		seen[n] = true
	}
	for _, name := range listUserMemoryProviderNames(profileHome) {
		if !seen[name] {
			options = append(options, name)
			seen[name] = true
		}
	}
	current := normalizeMemoryProviderName(cfgGet(cfg, "memory", "provider"))
	if current != "" && !seen[current] {
		options = append(options, current)
	}
	return options
}

func normalizeMemoryProviderName(name any) string {
	var s string
	if name != nil {
		if v, ok := name.(string); ok {
			s = strings.TrimSpace(v)
		}
	}
	if coreMemoryProviderSentinels[strings.ToLower(s)] {
		return ""
	}
	return s
}

func listUserMemoryProviderNames(profileHome string) []string {
	root := pluginScanRoot(profileHome)
	if root == "" {
		return nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if name == "" || strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") {
			continue
		}
		child := filepath.Join(root, name)
		resolved, ok := resolveUnderRoot(child, profileHome)
		if !ok {
			continue
		}
		if !isMemoryProviderDir(resolved) {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func isMemoryProviderDir(path string) bool {
	initFile := filepath.Join(path, "__init__.py")
	if !withinScanRoot(path, initFile) {
		return false
	}
	st, err := os.Lstat(initFile)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		return false
	}
	data, err := os.ReadFile(initFile)
	if err != nil {
		return false
	}
	if len(data) > 8192 {
		data = data[:8192]
	}
	src := string(data)
	return strings.Contains(src, "register_memory_provider") || strings.Contains(src, "MemoryProvider")
}

// pluginTerminalBackendNames is official merge typography with a fail-soft
// empty plugin list: live discover_plugins / terminal_env_registry stays leftover.
func pluginTerminalBackendNames(existing []string, profileHome string) []string {
	_ = existing
	_ = profileHome
	return nil
}

func pluginScanRoot(profileHome string) string {
	if profileHome == "" {
		return ""
	}
	dir := filepath.Join(profileHome, "plugins")
	resolved, ok := resolveUnderRoot(dir, profileHome)
	if !ok {
		return ""
	}
	return resolved
}

func resolveUnderRoot(path, homeDir string) (string, bool) {
	processRoot := dashboardProfilesRoot()
	if !withinRoot(homeDir, path) && (processRoot == "" || !withinRoot(processRoot, path)) {
		// Still allow a clean path that is under homeDir after cleaning.
		if !withinRoot(homeDir, filepath.Clean(path)) {
			return "", false
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", false
	}
	resolved := path
	if info.Mode()&os.ModeSymlink != 0 {
		link, err := filepath.EvalSymlinks(path)
		if err != nil {
			return "", false
		}
		if !withinRoot(homeDir, link) && (processRoot == "" || !withinRoot(processRoot, link)) {
			return "", false
		}
		resolved = link
		info, err = os.Stat(resolved)
		if err != nil {
			return "", false
		}
	}
	if !info.IsDir() {
		return "", false
	}
	if !withinRoot(homeDir, resolved) && (processRoot == "" || !withinRoot(processRoot, resolved)) {
		return "", false
	}
	return resolved, true
}

func withinScanRoot(root, path string) bool {
	return withinRoot(root, path)
}
