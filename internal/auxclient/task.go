// Package auxclient is the G0 auxiliary-model client: resolve per-task
// credentials (auxiliary.<task>) and run short LLM calls over the same
// api_modes the agent loop already dials (chat_completions,
// anthropic_messages, codex_responses, gemini native).
//
// Full official recovery (transient retries, fallback_chain, pool rotation,
// MoA) is intentionally iterative — this package lands the shared resolve +
// call surface that profile describe --auto, curator ReviewRunner, compress,
// and kanban aux slots need first.
package auxclient

import (
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// TaskBlock is one auxiliary.<task> block (_aux shape + optional fields).
type TaskBlock struct {
	Provider        string
	Model           string
	BaseURL         string
	APIKey          string
	APIMode         string // optional force: chat_completions|anthropic_messages|codex_responses
	TimeoutSec      float64
	ReasoningEffort string
	ExtraBody       map[string]any
	Raw             *pyval.Map
}

// LoadTask reads auxiliary.<task> from the deep-merged config (defaults + user).
// Missing task returns the DEFAULT_CONFIG block when present, else an empty
// auto block.
func LoadTask(task string) TaskBlock {
	task = strings.TrimSpace(task)
	cfg, err := config.Load(home.ConfigPath())
	if err != nil || cfg == nil {
		cfg = config.Defaults()
	}
	return TaskFromConfig(cfg, task)
}

// TaskFromConfig is LoadTask against an already-loaded merged config.
func TaskFromConfig(cfg *pyval.Map, task string) TaskBlock {
	out := TaskBlock{Provider: "auto"}
	if cfg == nil || strings.TrimSpace(task) == "" {
		return out
	}
	aux, _ := cfg.M["auxiliary"].(*pyval.Map)
	if aux == nil {
		return out
	}
	block, _ := aux.M[task].(*pyval.Map)
	if block == nil {
		return out
	}
	out.Raw = block
	out.Provider = strField(block, "provider", "auto")
	out.Model = strField(block, "model", "")
	out.BaseURL = strField(block, "base_url", "")
	out.APIKey = strField(block, "api_key", "")
	out.APIMode = strField(block, "api_mode", "")
	out.ReasoningEffort = strField(block, "reasoning_effort", "")
	out.TimeoutSec = floatField(block, "timeout", 0)
	if eb, ok := block.M["extra_body"].(*pyval.Map); ok && eb != nil {
		out.ExtraBody = map[string]any{}
		for _, k := range eb.Keys {
			out.ExtraBody[k] = eb.M[k]
		}
	}
	return out
}

func strField(m *pyval.Map, key, def string) string {
	if m == nil {
		return def
	}
	v, ok := m.M[key]
	if !ok || v == nil {
		return def
	}
	s := strings.TrimSpace(pyval.Str(v))
	if s == "" {
		return def
	}
	return s
}

func floatField(m *pyval.Map, key string, def float64) float64 {
	if m == nil {
		return def
	}
	v, ok := m.M[key]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return def
		}
		return f
	default:
		f, err := strconv.ParseFloat(strings.TrimSpace(pyval.Str(v)), 64)
		if err != nil {
			return def
		}
		return f
	}
}
