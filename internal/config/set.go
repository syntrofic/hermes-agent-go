package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// CLIError is a user-facing command error (printed to stderr, given Code).
type CLIError struct {
	Msg  string
	Code int
	Out  bool // if true, write Msg to stdout instead of stderr
}

func (e *CLIError) Error() string { return e.Msg }

var terminalConfigEnv = map[string]string{
	"backend": "TERMINAL_ENV",
}

func init() {
	for _, k := range []string{
		"modal_mode", "degraded_mode", "cwd", "temp_dir", "timeout", "lifetime_seconds",
		"docker_image", "docker_forward_env", "modal_image",
		"daytona_image", "vercel_runtime", "vercel_image", "ssh_host", "ssh_user", "ssh_port", "ssh_key",
		"container_cpu", "container_memory", "container_disk", "container_persistent",
		"docker_volumes", "docker_env", "docker_mount_cwd_to_workspace", "docker_network",
		"docker_extra_args", "docker_shm_size", "docker_run_as_host_user", "docker_snap_compat",
		"docker_persist_across_processes", "docker_shared_container_key",
		"docker_orphan_reaper", "sandbox_dir", "persistent_shell", "home_mode",
	} {
		terminalConfigEnv[k] = "TERMINAL_" + strings.ToUpper(k)
	}
}

func terminalEnvVarForKey(key string) string {
	if !strings.HasPrefix(key, "terminal.") {
		return ""
	}
	return terminalConfigEnv[key[len("terminal."):]]
}

func terminalEnvValue(v any) string {
	switch v.(type) {
	case *pyval.Map, []any:
		return pyval.JSONDumps(v)
	case bool:
		if v.(bool) {
			return "True"
		}
		return "False"
	case nil:
		return "None"
	}
	return pyval.Str(v)
}

func invalid(msg string) *CLIError { return &CLIError{Msg: msg, Code: 1} }

func usage(msg string) *CLIError { return &CLIError{Msg: msg, Code: 1, Out: true} }

var knownContainerTypes = map[string]string{
	"custom_providers": "list", "providers": "mapping",
	"model.aliases": "mapping", "model_aliases": "mapping",
	"plugins.enabled": "list", "plugins.disabled": "list",
	"model_catalog.excluded_providers": "list",
}

var scalarAsOneItem = map[string]bool{"agent.disabled_toolsets": true, "skills.disabled": true}

func expectedContainerType(key string, user *pyval.Map) string {
	parts := SplitKeyPath(key)
	schema, _ := DefaultValueForKey(key)
	// DefaultValueForKey returns false for dicts; walk manually
	schemaNode := walkDefault(parts)
	if len(parts) == 1 {
		if _, ok := schemaNode.(*pyval.Map); ok {
			schemaNode = nil
		}
	}
	existing, _ := GetNested(user, parts)
	for _, node := range []any{schemaNode, knownContainerTypes[key], existing} {
		if _, ok := node.(*pyval.Map); ok || node == "mapping" {
			return "mapping"
		}
		if _, ok := node.([]any); ok || node == "list" {
			return "list"
		}
		_ = schema
	}
	return ""
}

func walkDefault(parts []string) any {
	node := any(Defaults())
	for _, p := range parts {
		m, ok := node.(*pyval.Map)
		if !ok {
			return nil
		}
		v, exists := m.Get(p)
		if !exists {
			return nil
		}
		node = v
	}
	return node
}

func refuseContainer(key string, value any, user *pyval.Map, force bool) (any, error) {
	expected := expectedContainerType(key, user)
	if expected == "" {
		return value, nil
	}
	if expected == "list" {
		if s, ok := value.(string); ok && scalarAsOneItem[key] {
			return []any{s}, nil
		}
		if _, ok := value.([]any); ok {
			return value, nil
		}
	} else {
		if _, ok := value.(*pyval.Map); ok {
			return value, nil
		}
		if force {
			return value, nil
		}
	}
	got := "string"
	if _, ok := value.(string); !ok && value != nil {
		got = fmt.Sprintf("%T", value)
		switch value.(type) {
		case int64, int, *pyval.Map:
			got = typeName(value)
		}
		got = typeName(value)
	}
	literal := "[item, ...]"
	if expected == "mapping" {
		literal = "{key: value}"
	}
	return nil, invalid(fmt.Sprintf("✗ Cannot set '%s': it must be a %s, got a %s — nothing was written.\n  Pass a YAML/JSON literal, e.g.:\n    hermes config set %s '%s'\n  or edit config.yaml directly.", key, expected, got, key, literal))
}

func typeName(v any) string {
	switch v.(type) {
	case bool:
		return "bool"
	case int, int64:
		return "int"
	case float64:
		return "float"
	case *pyval.Map:
		return "dict"
	case []any:
		return "list"
	case nil:
		return "NoneType"
	}
	return fmt.Sprintf("%T", v)
}

func guardSection(key string, value any, user *pyval.Map, force bool) (string, []string, error) {
	var notes []string
	existing, has := user.Get(key)
	kind := "list"
	if _, ok := value.(*pyval.Map); ok {
		kind = "mapping"
	}
	em, existingIsMap := existing.(*pyval.Map)
	if key == "model" && !force {
		_, isList := value.([]any)
		if isList || (isMap(value) && existingIsMap) {
			return key, nil, invalid("✗ Cannot set 'model' to a " + kind + " — the bare 'model' shorthand takes a model id, and a container value has no slot there.\n  Set the section's keys individually instead:\n    hermes config set model.provider <provider>\n    hermes config set model.default <model-id>\n  Or replace the whole section deliberately:\n    hermes config set --force model '{provider: <provider>, default: <model-id>}'")
		}
	}
	if strings.Contains(key, ".") || !has || !existingIsMap {
		return key, notes, nil
	}
	if key == "model" {
		if force {
			what := "a scalar"
			if isMap(value) || isList(value) {
				what = "the given " + kind
			}
			notes = append(notes, fmt.Sprintf("⚠ Replacing entire 'model' section with %s (discarding %d existing sub-key(s))", what, len(em.Keys)))
			return key, notes, nil
		}
		notes = append(notes, fmt.Sprintf("✓ Redirecting bare 'model' to 'model.default' (preserving %d existing model sub-key(s))", len(em.Keys)))
		return "model.default", notes, nil
	}
	if force {
		return key, notes, nil
	}
	sub := em.Keys
	var b strings.Builder
	fmt.Fprintf(&b, "✗ Cannot set '%s' to a scalar — '%s' is a configuration section with %d sub-key(s).", key, key, len(sub))
	if len(sub) > 0 {
		n := len(sub)
		if n > 8 {
			n = 8
		}
		b.WriteString("\n  Sub-keys: ")
		b.WriteString(strings.Join(sub[:n], ", "))
		if len(sub) > 8 {
			fmt.Fprintf(&b, "\n  ... and %d more", len(sub)-8)
		}
	}
	fmt.Fprintf(&b, "\n  Use a dotted path to set a specific leaf key:\n    hermes config set %s.<sub-key> <value>\n  Or use --force to replace the entire section:\n    hermes config set --force %s %s", key, key, pyRepr(value))
	return key, notes, invalid(b.String())
}

func isList(v any) bool { _, ok := v.([]any); return ok }

func pyRepr(v any) string {
	return pyval.Repr(v)
}

func maskDisplay(key string, value any) string {
	if t := maskableText(value); t != "" && IsSecretConfigKey(key) && !IsEnvReference(t) {
		return MaskSecret(t)
	}
	// Python bool displays as True/False in the set confirmation.
	switch x := value.(type) {
	case bool:
		if x {
			return "True"
		}
		return "False"
	case nil:
		return "None"
	case *pyval.Map, []any:
		return pyval.Str(x)
	}
	return pyval.Str(value)
}

func validKeyOrErr(key string) error {
	if key != strings.TrimSpace(key) || strings.TrimSpace(key) == "" {
		return invalid(fmt.Sprintf("✗ Invalid config key: %q (empty or surrounding whitespace).", key))
	}
	for _, p := range SplitKeyPath(key) {
		if p == "" {
			return invalid(fmt.Sprintf("✗ Invalid config key: %q — contains an empty path segment (leading, trailing, or doubled '.').", key))
		}
	}
	return nil
}

// SetResult is the outcome of a config set.
type SetResult struct {
	Stdout   string
	Path     string
	Key      string
	Value    any
	ViaEnv   bool
	Warnings []string
}

// Set applies `hermes config set` (supported subset) to the current HERMES_HOME.
func Set(key, rawValue string, force bool) (*SetResult, error) {
	if err := validKeyOrErr(key); err != nil {
		return nil, err
	}
	if IsEnvConfigKey(key) || IsEnvSettingKey(key) {
		name := strings.ToUpper(key)
		if err := SaveEnvValue(name, rawValue); err != nil {
			return nil, invalid("✗ " + err.Error())
		}
		msgKey := key
		if !IsEnvConfigKey(key) && IsEnvSettingKey(key) {
			msgKey = name
		}
		return &SetResult{
			Stdout: fmt.Sprintf("✓ Set %s in %s\n", msgKey, home.EnvPath()),
			Path:   home.EnvPath(),
			Key:    msgKey,
			ViaEnv: true,
		}, nil
	}
	path := home.ConfigPath()
	src, err := readFileOrEmpty(path)
	if err != nil {
		return nil, invalid("✗ " + err.Error())
	}
	origSrc := src
	user, err := LoadUser(path)
	if err != nil {
		return nil, invalid("✗ " + err.Error())
	}
	var invalidMsg string
	value := CoerceSetValue(key, rawValue, func(msg string) { invalidMsg = msg })
	if invalidMsg != "" {
		return nil, invalid(invalidMsg)
	}
	if mv, ok := user.Get("model"); ok {
		if _, isStr := mv.(string); isStr && strings.HasPrefix(strings.ToLower(strings.TrimSpace(key)), "model.") && truthy(mv) {
			m := pyval.NewMap()
			m.Set("default", mv)
			user.Set("model", m)
			var e error
			src, e = YAMLSet(src, "model", m)
			if e != nil {
				return nil, e
			}
		}
	}
	var notes []string
	key, notes, err = guardSection(key, value, user, force)
	if err != nil {
		return nil, err
	}
	value, err = refuseContainer(key, value, user, force)
	if err != nil {
		return nil, err
	}
	if IsKeyManaged(key) {
		return nil, invalid(fmt.Sprintf("✗ %s is pinned by the managed configuration and cannot be changed with `hermes config set`.", key))
	}
	value, secretNote, err := ConfigSetSecretValue(key, value, user)
	if err != nil {
		return nil, err
	}
	routeNotice := StaleRouteNotice(user, key, value)
	if routeNotice != "" {
		// Reflect in-place pops from the route guard in the YAML source.
		for _, rk := range []string{"base_url", "api_mode"} {
			prefix := ""
			parts := SplitKeyPath(key)
			if len(parts) >= 2 && strings.EqualFold(parts[len(parts)-1], "provider") {
				prefix = strings.Join(parts[:len(parts)-1], ".") + "." + rk
				if _, ok := GetNested(user, SplitKeyPath(prefix)); !ok {
					var e error
					src, _, e = YAMLUnset(src, prefix)
					if e != nil {
						return nil, e
					}
				}
			}
		}
	}
	known, suggestion := ValidateKey(key)
	if !known && !force && IsWrongPrefixSuggestion(key, suggestion) {
		return nil, invalid(unknownSubkeyRefusal(key, suggestion))
	}
	if err := SetNested(user, key, value); err != nil {
		return nil, invalid("✗ " + err.Error())
	}
	if err := writeConfigUpdate(path, origSrc, user); err != nil {
		return nil, err
	}
	if ev := terminalEnvVarForKey(key); ev != "" && key != "terminal.cwd" {
		_ = SaveEnvValue(ev, terminalEnvValue(value))
	}
	var b strings.Builder
	if secretNote != "" {
		b.WriteString(secretNote)
		b.WriteByte('\n')
	}
	for _, n := range notes {
		b.WriteString(n)
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "✓ Set %s = %s in %s\n", key, maskDisplay(key, value), path)
	if routeNotice != "" {
		b.WriteString(routeNotice)
		if !strings.HasSuffix(routeNotice, "\n") {
			b.WriteByte('\n')
		}
	}
	if !known && !force {
		b.WriteString(unknownKeyNotice(key, suggestion))
	}
	return &SetResult{Stdout: b.String(), Path: path, Key: key, Value: value}, nil
}

func unknownSubkeyRefusal(key, suggestion string) string {
	// hermes_cli/config_key_notices.unknown_subkey_refusal — keep close; goldens will pin the text.
	return fmt.Sprintf("✗ Unknown config key '%s'. Did you mean: %s\n  Nothing was written. Use --force to write this key anyway.", key, suggestion)
}

func unknownKeyNotice(key, suggestion string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "⚠ '%s' is not a recognized config key — it was saved anyway, but Hermes may not read it.\n", key)
	if suggestion != "" {
		fmt.Fprintf(&b, "  Did you mean: %s\n", suggestion)
	}
	if len(SplitKeyPath(key)) == 1 {
		b.WriteString("  (Custom top-level keys are supported and bridged to the environment for skills/external tools. Use --force to skip this notice.)\n")
	} else {
		b.WriteString("  (Use --force to skip this notice.)\n")
	}
	return b.String()
}

// Unset applies `hermes config unset`.
func Unset(key string) (string, error) {
	if IsEnvConfigKey(key) || IsEnvSettingKey(key) {
		name := key
		if IsEnvSettingKey(key) {
			name = strings.ToUpper(key)
		} else {
			name = strings.ToUpper(key)
		}
		found, err := RemoveEnvValue(name)
		if err != nil {
			return "", invalid("✗ " + err.Error())
		}
		if !found {
			return "", invalid("Config key not set: " + key)
		}
		show := key
		if !IsEnvConfigKey(key) && IsEnvSettingKey(key) {
			show = strings.ToUpper(key)
		}
		return fmt.Sprintf("✓ Unset %s from %s\n", show, home.EnvPath()), nil
	}
	path := home.ConfigPath()
	src, err := readFileOrEmpty(path)
	if err != nil {
		return "", invalid("✗ " + err.Error())
	}
	user, err := LoadUser(path)
	if err != nil {
		return "", invalid("✗ " + err.Error())
	}
	removed := UnsetNested(user, key)
	if ev := terminalEnvVarForKey(key); ev != "" && key != "terminal.cwd" {
		if efound, e := RemoveEnvValue(ev); e == nil && efound {
			removed = true
		}
	}
	if !removed {
		return "", invalid("Config key not set: " + key)
	}
	if err := writeConfigUpdate(path, src, user); err != nil {
		return "", err
	}
	return fmt.Sprintf("✓ Unset %s from %s\n", key, path), nil
}

// RequireReadable returns a fail-closed error when config.yaml exists but does not parse.
func RequireReadable(path string) error {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil
	}
	_, err := LoadUser(path)
	return err
}

// writeConfigUpdate is the file backend's keyed write (write_config_keys → write_path):
// the ruamel round-trip dump of the edited document (values via _rt_value, so \"off\" is double-quoted), then drop_other_access
// (the file keeps its mode minus the "other" bits; a new file is 0644 → 0640).
func writeConfigUpdate(path string, src []byte, state *pyval.Map) error {
	out, err := RoundTripMerge(src, state)
	if err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	if err := WriteUserConfig(path, out); err != nil {
		return err
	}
	return os.Chmod(path, mode&^0o007)
}
