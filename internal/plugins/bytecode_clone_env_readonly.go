package plugins

import (
	"fmt"
	"path/filepath"
	"strings"
)

// BytecodeCacheFixture is one __pycache__ dir under a plugin tree for clear planning.
// RemovedSuccessfully stands in for "rmtree then not exists" without deleting.
type BytecodeCacheFixture struct {
	RelPath             string // TESTONLY relative path ending in __pycache__
	IsDir               bool
	RemovedSuccessfully bool // would increment the official counter
}

// IsPluginBytecodeCacheName reports whether a path basename is __pycache__.
func IsPluginBytecodeCacheName(name string) bool {
	return name == "__pycache__"
}

// PlanClearPluginBytecode mirrors _clear_plugin_bytecode's count over fixtures.
// Does not delete directories or walk disk. OSError-equivalent → return 0 via
// walkError=true.
func PlanClearPluginBytecode(caches []BytecodeCacheFixture, walkError bool) int {
	if walkError {
		return 0
	}
	removed := 0
	for _, c := range caches {
		if !c.IsDir || !IsPluginBytecodeCacheName(filepath.Base(filepath.Clean(c.RelPath))) {
			continue
		}
		if c.RemovedSuccessfully {
			removed++
		}
	}
	return removed
}

// FilterBytecodeCachePaths keeps only __pycache__ directory basenames from a
// fixture path list (no disk I/O).
func FilterBytecodeCachePaths(relPaths []string) []string {
	var out []string
	for _, p := range relPaths {
		base := filepath.Base(filepath.Clean(p))
		if IsPluginBytecodeCacheName(base) {
			out = append(out, p)
		}
	}
	return out
}

// CloneTimeoutInvalidWarning is the logger warning when the config value is not a positive int.
func CloneTimeoutInvalidWarning() string {
	return fmt.Sprintf(
		"plugins.clone_timeout_seconds must be a positive integer; using %ds",
		DefaultCloneTimeoutSeconds)
}

// CloneTimeoutClampWarning is the logger warning when the value exceeds the max.
func CloneTimeoutClampWarning() string {
	return fmt.Sprintf(
		"plugins.clone_timeout_seconds exceeds %ds; clamping",
		MaxCloneTimeoutSeconds)
}

// ResolveCloneTimeoutResult is ClampCloneTimeoutSeconds plus the warning that would log.
type ResolveCloneTimeoutResult struct {
	Seconds int
	Warning string // empty when the raw value was accepted as-is
}

// ResolveCloneTimeoutSeconds mirrors _clone_timeout_seconds over a raw fixture
// value. boolValue=true treats the value as Python bool (invalid). No config read.
func ResolveCloneTimeoutSeconds(raw int, boolValue bool) ResolveCloneTimeoutResult {
	if boolValue || raw < 1 {
		return ResolveCloneTimeoutResult{
			Seconds: DefaultCloneTimeoutSeconds,
			Warning: CloneTimeoutInvalidWarning(),
		}
	}
	if raw > MaxCloneTimeoutSeconds {
		return ResolveCloneTimeoutResult{
			Seconds: MaxCloneTimeoutSeconds,
			Warning: CloneTimeoutClampWarning(),
		}
	}
	return ResolveCloneTimeoutResult{Seconds: raw}
}

// ResolveCloneTimeoutFromAny mirrors the isinstance checks over a loosely typed fixture.
// Accepts int-like values; bool, float, string, nil → invalid → default + warning.
func ResolveCloneTimeoutFromAny(raw any) ResolveCloneTimeoutResult {
	switch v := raw.(type) {
	case nil:
		return ResolveCloneTimeoutSeconds(0, false)
	case bool:
		return ResolveCloneTimeoutSeconds(0, true)
	case int:
		return ResolveCloneTimeoutSeconds(v, false)
	case int64:
		return ResolveCloneTimeoutSeconds(int(v), false)
	case float64:
		// Python bool is int subclass but float is not accepted as int
		return ResolveCloneTimeoutSeconds(0, false)
	default:
		return ResolveCloneTimeoutSeconds(0, false)
	}
}

// MissingEnvPromptHeader is _prompt_plugin_env_vars' intro line (plain).
func MissingEnvPromptHeader(pluginName string) string {
	if strings.TrimSpace(pluginName) == "" {
		pluginName = "this plugin"
	}
	return fmt.Sprintf("%s requires the following environment variables:", pluginName)
}

// MissingEnvSpecLine is one requires_env display line (name — desc).
// Does not echo secret values (none are present yet).
func MissingEnvSpecLine(name, description string) string {
	if description != "" {
		return fmt.Sprintf("  %s — %s", name, description)
	}
	return "  " + name
}

// MissingEnvURLHint is the "Get yours at" line (TESTONLY urls only in fixtures).
func MissingEnvURLHint(url string) string {
	return fmt.Sprintf("  Get yours at: %s", url)
}

// MissingEnvPromptLabel is the input prompt label (no TTY read).
func MissingEnvPromptLabel(name string) string {
	return fmt.Sprintf("  %s: ", name)
}

// MissingEnvInterruptSkip is the EOF/KeyboardInterrupt skip typography.
// displayHome is display_hermes_home() fixture (e.g. "~/.hermes" or TESTONLY home label).
func MissingEnvInterruptSkip(displayHome string) string {
	return fmt.Sprintf("  Skipped (you can set these later in %s/.env)", displayHome)
}

// MissingEnvEmptySkip is the empty-value skip typography for one var.
func MissingEnvEmptySkip(name, displayHome string) string {
	return fmt.Sprintf("  Skipped (set %s in %s/.env later)", name, displayHome)
}

// MissingEnvSavedLine is the success typography after save_env_value (no write).
func MissingEnvSavedLine(displayHome string) string {
	return fmt.Sprintf("✓ Saved to %s/.env", displayHome)
}

// PlanMissingEnvPromptStep classifies one prompt iteration without TTY or .env write.
type MissingEnvPromptStepKind string

const (
	MissingEnvStepInterrupt MissingEnvPromptStepKind = "interrupt"
	MissingEnvStepEmpty     MissingEnvPromptStepKind = "empty"
	MissingEnvStepWouldSave MissingEnvPromptStepKind = "would_save"
)

// PlanMissingEnvPromptStep returns the console line for one answered/skipped var.
// valuePresent=false and interrupt=false → empty skip; interrupt → interrupt skip
// (stops the loop); valuePresent → saved line (caller must NOT write).
// Secret specs use the same lines — never echo the value.
func PlanMissingEnvPromptStep(name, displayHome string, interrupt, valuePresent bool) (MissingEnvPromptStepKind, string) {
	if interrupt {
		return MissingEnvStepInterrupt, MissingEnvInterruptSkip(displayHome)
	}
	if !valuePresent {
		return MissingEnvStepEmpty, MissingEnvEmptySkip(name, displayHome)
	}
	return MissingEnvStepWouldSave, MissingEnvSavedLine(displayHome)
}

// MissingEnvNames lists unset requires_env names for dashboard payloads (fixture env map).
func MissingEnvNames(manifest map[string]any, env map[string]string) []string {
	specs := MissingEnvSpecs(manifest, env)
	out := make([]string, 0, len(specs))
	for _, s := range specs {
		if n, ok := s["name"].(string); ok && n != "" {
			out = append(out, n)
		}
	}
	return out
}

