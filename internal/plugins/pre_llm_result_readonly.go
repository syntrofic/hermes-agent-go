package plugins

import (
	"strings"
)

// DefaultShellHookBlockMessage is agent.shell_hooks._DEFAULT_BLOCK_MESSAGE.
const DefaultShellHookBlockMessage = "Blocked by shell hook."

// PreLlmCallKind classifies a pre_llm_call callback return.
type PreLlmCallKind int

const (
	PreLlmIgnore PreLlmCallKind = iota
	PreLlmContext
	PreLlmBlock
)

// PreLlmCallEffect is the interpreted contribution of one pre_llm_call result.
type PreLlmCallEffect struct {
	Kind    PreLlmCallKind
	Context string // when Kind==PreLlmContext
	Message string // when Kind==PreLlmBlock (already stripped)
}

// InterpretPreLlmCallResult mirrors _collect_pre_llm_call_context's per-result
// handling for plugin returns (no invoke / no spill).
func InterpretPreLlmCallResult(r any) PreLlmCallEffect {
	switch v := r.(type) {
	case map[string]any:
		if action, _ := v["action"].(string); action == "block" {
			msg, _ := v["message"].(string)
			msg = strings.TrimSpace(msg)
			if msg == "" {
				return PreLlmCallEffect{Kind: PreLlmIgnore}
			}
			return PreLlmCallEffect{Kind: PreLlmBlock, Message: msg}
		}
		if ctx, ok := v["context"]; ok && ctx != nil {
			s := strings.TrimSpace(asStringish(ctx))
			if s == "" {
				return PreLlmCallEffect{Kind: PreLlmIgnore}
			}
			return PreLlmCallEffect{Kind: PreLlmContext, Context: asStringish(ctx)}
		}
	case string:
		if strings.TrimSpace(v) == "" {
			return PreLlmCallEffect{Kind: PreLlmIgnore}
		}
		return PreLlmCallEffect{Kind: PreLlmContext, Context: v}
	}
	return PreLlmCallEffect{Kind: PreLlmIgnore}
}

func asStringish(v any) string {
	switch x := v.(type) {
	case string:
		return x
	default:
		return ""
	}
}

// CollectPreLlmCallEffects joins context pieces with "\n\n" and accumulates
// block messages — fixture-only, no spill/disk.
func CollectPreLlmCallEffects(results []any) (contextJoined string, blocks []string) {
	var parts []string
	for _, r := range results {
		eff := InterpretPreLlmCallResult(r)
		switch eff.Kind {
		case PreLlmBlock:
			blocks = append(blocks, eff.Message)
		case PreLlmContext:
			parts = append(parts, eff.Context)
		}
	}
	return strings.Join(parts, "\n\n"), blocks
}

// ShellBlockMessage is shell_hooks._block_message (primary wins).
func ShellBlockMessage(primary, secondary any) string {
	raw := primary
	if raw == nil || raw == "" {
		raw = secondary
	}
	if s, ok := raw.(string); ok && s != "" {
		return s
	}
	return DefaultShellHookBlockMessage
}

// ParsePreLlmCallShellShape is shell_hooks._parse_pre_llm_call over a fixture dict
// (Hermes action / Claude decision dialects, else context). No process spawn.
func ParsePreLlmCallShellShape(data map[string]any) map[string]string {
	if data == nil {
		return nil
	}
	dialects := []struct {
		verb, primary, secondary string
	}{
		{"action", "message", "reason"},
		{"decision", "reason", "message"},
	}
	for _, d := range dialects {
		if data[d.verb] == "block" {
			return map[string]string{
				"action":  "block",
				"message": ShellBlockMessage(data[d.primary], data[d.secondary]),
			}
		}
	}
	if ctx, ok := data["context"].(string); ok && strings.TrimSpace(ctx) != "" {
		return map[string]string{"context": ctx}
	}
	return nil
}

// SystemPromptSectionIDError is register_system_prompt_section id ValueError typography.
func SystemPromptSectionIDError() string {
	return "system prompt section id must be 1-128 lowercase characters using letters, numbers, '.', '_', or '-'"
}
