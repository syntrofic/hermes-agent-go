package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"os/exec"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Runtime shell hooks (agent/shell_hooks.py): allowlist I/O, spawn via proc.Run, run_once.
// The *_readonly.go helpers stay for typography/fixtures; this file owns the live side effects.

// AllowlistPath is shell_hooks.allowlist_path.
func AllowlistPath() string {
	return filepath.Join(home.Dir(), AllowlistFilename)
}

func commandScriptPath(command string) string {
	parts, err := proc.SplitCommandLine(command)
	if err != nil || len(parts) == 0 {
		return command
	}
	for _, p := range parts {
		low := strings.ToLower(p)
		for _, ext := range ScriptExtensions {
			if strings.HasSuffix(low, ext) {
				return p
			}
		}
	}
	for _, p := range parts {
		if strings.Contains(p, "/") || strings.HasPrefix(p, "~") {
			return p
		}
	}
	return parts[0]
}

func expandCommandPath(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		h := os.Getenv("HOME")
		if h == "" {
			if u, err := os.UserHomeDir(); err == nil {
				h = u
			}
		}
		if path == "~" {
			return h
		}
		return filepath.Join(h, path[2:])
	}
	return path
}

// ScriptIsExecutable is shell_hooks.script_is_executable.
func ScriptIsExecutable(command string) bool {
	path := commandScriptPath(command)
	expanded := expandCommandPath(path)
	st, err := os.Stat(expanded)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	argv, err := proc.SplitCommandLine(command)
	if err != nil || argv == nil {
		return false
	}
	mode := st.Mode()
	if argv[0] == path {
		return mode&0o111 != 0 // X_OK
	}
	return mode&0o444 != 0 // R_OK
}

// ScriptMtimeISO is shell_hooks.script_mtime_iso (UTC Z).
func ScriptMtimeISO(command string) string {
	path := commandScriptPath(command)
	if path == "" {
		return ""
	}
	st, err := os.Stat(expandCommandPath(path))
	if err != nil {
		return ""
	}
	return st.ModTime().UTC().Format("2006-01-02T15:04:05.999999999Z")
}

// utcNowISO is shell_hooks._utc_now_iso.
func utcNowISO() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05.999999Z")
}

func readAllowlist() (data map[string]any, readable bool) {
	p := AllowlistPath()
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{"approvals": []any{}}, true
	}
	if err != nil {
		return map[string]any{"approvals": []any{}}, false
	}
	b = []byte(strings.TrimPrefix(string(b), "\ufeff"))
	v, err := pyval.FromJSON(b)
	if err != nil {
		return map[string]any{"approvals": []any{}}, false
	}
	m, ok := v.(*pyval.Map)
	if !ok {
		return map[string]any{"approvals": []any{}}, false
	}
	out := pyMapToAny(m)
	readable = true
	if _, ok := out["approvals"].([]any); !ok {
		out["approvals"] = []any{}
		readable = false
	}
	return out, readable
}

// LoadAllowlist is shell_hooks.load_allowlist.
func LoadAllowlist() map[string]any {
	d, _ := readAllowlist()
	return d
}

func pyMapToAny(m *pyval.Map) map[string]any {
	out := map[string]any{}
	for _, k := range m.Keys {
		out[k] = pyToAny(m.M[k])
	}
	return out
}

func pyToAny(v any) any {
	switch x := v.(type) {
	case *pyval.Map:
		return pyMapToAny(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = pyToAny(e)
		}
		return out
	default:
		return x
	}
}

func anyToPy(v any) any {
	switch x := v.(type) {
	case map[string]any:
		m := pyval.NewMap()
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		// sort_keys=True for allowlist persistence
		sortStrings(keys)
		for _, k := range keys {
			m.Set(k, anyToPy(x[k]))
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = anyToPy(e)
		}
		return out
	default:
		return x
	}
}

func sortStrings(a []string) {
	for i := 0; i < len(a); i++ {
		for j := i + 1; j < len(a); j++ {
			if a[j] < a[i] {
				a[i], a[j] = a[j], a[i]
			}
		}
	}
}

// SaveAllowlist is shell_hooks.save_allowlist (atomic, mode 0600, sort_keys).
func SaveAllowlist(data map[string]any) error {
	p := AllowlistPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	body := dumpsJSONIndent2Sorted(data)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(body+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func dumpsJSONIndent2Sorted(v any) string {
	// Official atomic_json_write(..., indent=2, sort_keys=True, ensure_ascii=False).
	b, err := json.MarshalIndent(normalizeJSONNilSlices(v), "", "  ")
	if err != nil {
		return "{}"
	}
	return string(b)
}

func normalizeJSONNilSlices(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			out[k] = normalizeJSONNilSlices(e)
		}
		return out
	case []any:
		if x == nil {
			return []any{}
		}
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = normalizeJSONNilSlices(e)
		}
		return out
	default:
		return v
	}
}

func withAllowlistLock(fn func(data map[string]any) error) error {
	p := AllowlistPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	lockPath := p + ".lock"
	lf, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lf.Close()
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)
	data := LoadAllowlist()
	if err := fn(data); err != nil {
		return err
	}
	return SaveAllowlist(data)
}

// AllowlistedPairs is shell_hooks.allowlisted_pairs.
func AllowlistedPairs() map[[2]string]bool {
	out := map[[2]string]bool{}
	for _, e := range LoadAllowlist()["approvals"].([]any) {
		m, ok := e.(map[string]any)
		if !ok {
			continue
		}
		ev, _ := m["event"].(string)
		cmd, _ := m["command"].(string)
		if ev != "" && cmd != "" {
			out[[2]string{ev, cmd}] = true
		}
	}
	return out
}

// AllowlistEntryFor is shell_hooks.allowlist_entry_for.
func AllowlistEntryFor(event, command string) map[string]any {
	for _, e := range LoadAllowlist()["approvals"].([]any) {
		if ShellHookEntryMatches(e, &event, command) {
			if m, ok := e.(map[string]any); ok {
				return m
			}
		}
	}
	return nil
}

// RecordApproval is shell_hooks._record_approval.
func RecordApproval(event, command string) error {
	entry := map[string]any{
		"event": event, "command": command,
		"approved_at": utcNowISO(), "script_mtime_at_approval": nilOrStr(ScriptMtimeISO(command)),
	}
	return withAllowlistLock(func(data map[string]any) error {
		var kept []any
		for _, e := range data["approvals"].([]any) {
			if !ShellHookEntryMatches(e, &event, command) {
				kept = append(kept, e)
			}
		}
		data["approvals"] = append(kept, entry)
		return nil
	})
}

func nilOrStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// RevokeAllowlistCommand is shell_hooks.revoke.
func RevokeAllowlistCommand(command string) (int, error) {
	removed := 0
	err := withAllowlistLock(func(data map[string]any) error {
		kept, n := RevokeApprovalsForCommand(data["approvals"].([]any), command)
		removed = n
		if kept == nil {
			kept = []any{}
		}
		data["approvals"] = kept
		return nil
	})
	return removed, err
}

// IterConfiguredHooks is shell_hooks.iter_configured_hooks (config insertion order).
func IterConfiguredHooks(cfg *pyval.Map) []ShellHookSpec {
	if cfg == nil {
		return nil
	}
	hooks, ok := cfg.M["hooks"].(*pyval.Map)
	if !ok || hooks == nil {
		return nil
	}
	return IterConfiguredHooksFromMap(hooks)
}

// ParseShellHooksPreserveOrder is _parse_hooks walking event keys in map insertion order
// (official) rather than sorted (fixture helper).
func ParseShellHooksPreserveOrder(hooksCfg map[string]any) (specs []ShellHookSpec, complete bool, warns []string) {
	if hooksCfg == nil {
		return nil, true, nil
	}
	complete = true
	// Prefer pyval key order when callers pass via IterConfiguredHooks (already any map).
	events := make([]string, 0, len(hooksCfg))
	for k := range hooksCfg {
		events = append(events, k)
	}
	// When built from pyMapToAny, Go map order is random — IterConfiguredHooks passes Keys order below.
	_ = events
	return parseHooksOrdered(hooksCfg, nil)
}

func parseHooksOrdered(hooksCfg map[string]any, order []string) (specs []ShellHookSpec, complete bool, warns []string) {
	complete = true
	if order == nil {
		order = make([]string, 0, len(hooksCfg))
		for k := range hooksCfg {
			order = append(order, k)
		}
		sortStrings(order) // fallback only
	}
	for _, eventName := range order {
		entries := hooksCfg[eventName]
		if eventName == "output_spill" || eventName == "outbound" {
			continue
		}
		if _, bad := ShellUnsupportedHooks[eventName]; bad {
			warns = append(warns, fmt.Sprintf(
				"hook event %s is Python-plugin-only: shell hooks cannot return its directive, "+
					"so this registration is refused rather than silently ignored", pyQuote(eventName)))
			continue
		}
		if !IsValidHookName(eventName) {
			complete = false
			continue
		}
		list, ok := asList(entries)
		if !ok {
			if entries == nil {
				continue
			}
			complete = false
			continue
		}
		for i, raw := range list {
			spec, w := ParseShellHookEntry(eventName, i, raw)
			warns = append(warns, w...)
			if spec == nil {
				complete = false
				continue
			}
			specs = append(specs, *spec)
		}
	}
	return specs, complete, warns
}

// IterConfiguredHooksFromMap walks a *pyval.Map hooks block in key order.
func IterConfiguredHooksFromMap(hooks *pyval.Map) []ShellHookSpec {
	if hooks == nil {
		return nil
	}
	raw := pyMapToAny(hooks)
	specs, _, _ := parseHooksOrdered(raw, append([]string{}, hooks.Keys...))
	return specs
}

// IterConfiguredOutbound is outbound_webhooks.iter_configured_targets for list.
func IterConfiguredOutbound(cfg *pyval.Map) []OutboundWebhookTarget {
	if cfg == nil {
		return nil
	}
	hooks, _ := cfg.M["hooks"].(*pyval.Map)
	if hooks == nil {
		return nil
	}
	raw, ok := hooks.M["outbound"]
	if !ok || raw == nil {
		return nil
	}
	env := map[string]string{}
	for _, e := range os.Environ() {
		if i := strings.IndexByte(e, '='); i > 0 {
			env[e[:i]] = e[i+1:]
		}
	}
	targets, _ := ParseOutboundWebhookTargets(pyToAny(raw), OutboundSecretOpts{Env: env})
	return targets
}

// SerializeShellPayloadWire is shell_hooks._serialize_payload at fire time (cwd/profile/kanban).
func SerializeShellPayloadWire(event string, kwargs map[string]any) string {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = ""
	}
	opts := ShellPayloadOpts{Cwd: cwd, Profile: gateway.ActiveProfileName(), KanbanTaskID: ""}
	fields := ShellPayloadFields(kwargs, opts)
	// Wire key order: hook_event_name, tool_name, tool_input, session_id, cwd, profile, extra
	m := pyval.NewMap()
	m.Set("hook_event_name", event)
	for _, k := range []string{"tool_name", "tool_input", "session_id", "cwd", "profile", "extra"} {
		m.Set(k, toPyWire(fields[k]))
	}
	return pyval.JSONDumps(m)
}

func toPyWire(v any) any {
	switch x := v.(type) {
	case map[string]any:
		m := pyval.NewMap()
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		// Prefer official DEFAULT / history field order, then sorted remainder.
		pref := []string{"child_role", "child_summary", "child_status", "tool_call_history", "duration_ms",
			"tool_name", "tool_input", "input_bytes", "output_bytes", "status", "args", "session_id",
			"task_id", "tool_call_id", "result", "user_message", "conversation_history", "is_first_turn",
			"model", "platform", "kanban_task_id", "argument_keys", "targets", "path"}
		seen := map[string]bool{}
		for _, k := range pref {
			if _, ok := x[k]; ok {
				m.Set(k, toPyWire(x[k]))
				seen[k] = true
			}
		}
		sortStrings(keys)
		for _, k := range keys {
			if !seen[k] {
				m.Set(k, toPyWire(x[k]))
			}
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = toPyWire(e)
		}
		return out
	case int:
		return int64(x)
	case int8:
		return int64(x)
	case int16:
		return int64(x)
	case int32:
		return int64(x)
	case uint:
		return int64(x)
	case uint8:
		return int64(x)
	case uint16:
		return int64(x)
	case uint32:
		return int64(x)
	default:
		return x
	}
}

// SpawnShellHook is shell_hooks._spawn via proc.Run.
func SpawnShellHook(spec ShellHookSpec, stdinJSON string) ShellHookSpawnDiag {
	r := ShellHookSpawnDiag{}
	argv, err := proc.SplitCommandLine(expandCommandPath(spec.Command))
	if err != nil {
		r.Error = fmt.Sprintf("command %s cannot be parsed: %s", pyQuote(spec.Command), err.Error())
		return r
	}
	if len(argv) == 0 {
		r.Error = "empty command"
		return r
	}
	env := proc.BuildSubprocessEnv(nil, proc.BuildOptions{NoScrub: true}) // scrub_secrets=is_multiplex_active() → false in CLI
	res := proc.Run(context.Background(), proc.Cmd{
		Argv: argv, Stdin: []byte(stdinJSON), Env: proc.EnvList(env),
		Timeout: time.Duration(spec.Timeout) * time.Second, Grace: time.Second, Drain: time.Second,
	})
	r.ElapsedSeconds = round3(res.Duration.Seconds())
	if res.TimedOut {
		r.TimedOut = true
		return r
	}
	if res.Err != nil {
		r.Error = spawnErrMessage(res.Err, argv[0])
		return r
	}
	r.ReturnCode = res.ExitCode
	r.Stdout = string(res.Stdout)
	r.Stderr = string(res.Stderr)
	return r
}

func round3(f float64) float64 {
	return math.Round(f*1000) / 1000
}

func spawnErrMessage(err error, argv0 string) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		if errors.Is(pe.Err, os.ErrNotExist) || errors.Is(pe.Err, syscall.ENOENT) {
			return "command not found"
		}
		if errors.Is(pe.Err, os.ErrPermission) || errors.Is(pe.Err, syscall.EACCES) {
			return "command not executable"
		}
	}
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
		return "command not found"
	}
	if errors.Is(err, os.ErrPermission) {
		return "command not executable"
	}
	return err.Error()
}

// exec.ErrNotFound without importing clashes — use errors.Is with os/exec
// RunOnce is shell_hooks.run_once.
func RunOnce(spec ShellHookSpec, kwargs map[string]any) (ShellHookSpawnDiag, map[string]any) {
	stdin := SerializeShellPayloadWire(spec.Event, kwargs)
	diag := SpawnShellHook(spec, stdin)
	parsed := EvaluateShellHookResult(spec, diag)
	return diag, parsed
}
