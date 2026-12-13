package tools

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
)

func configValue(cfg any, path ...string) (any, bool) {
	switch value := cfg.(type) {
	case map[string]any:
		var current any = value
		for _, key := range path {
			mapped, ok := current.(map[string]any)
			if !ok {
				return nil, false
			}
			current, ok = mapped[key]
			if !ok {
				return nil, false
			}
		}
		return current, true
	}
	value, ok := config.GetNested(cfg, path)
	return value, ok
}

func stringSlice(value any) ([]string, bool) {
	switch list := value.(type) {
	case []string:
		return append([]string{}, list...), true
	case []any:
		out := make([]string, 0, len(list))
		for _, item := range list {
			text, ok := item.(string)
			if !ok {
				return nil, false
			}
			out = append(out, strings.TrimSpace(text))
		}
		return out, true
	}
	return nil, false
}
