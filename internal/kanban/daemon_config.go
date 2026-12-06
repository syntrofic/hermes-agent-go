package kanban

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func configuredKanbanPositiveInt(key string) *int {
	cfg, err := config.Load(home.ConfigPath())
	if err != nil || cfg == nil {
		return nil
	}
	raw, ok := cfg.Get("kanban")
	if !ok {
		return nil
	}
	km, ok := raw.(*pyval.Map)
	if !ok {
		return nil
	}
	v, _ := km.Get(key)
	return PositiveInt(v, nil)
}

func configuredDefaultAssignee() *string {
	cfg, err := config.Load(home.ConfigPath())
	if err != nil || cfg == nil {
		return nil
	}
	raw, ok := cfg.Get("kanban")
	if !ok {
		return nil
	}
	km, ok := raw.(*pyval.Map)
	if !ok {
		return nil
	}
	v, ok := km.Get("default_assignee")
	if !ok {
		return nil
	}
	s, ok := v.(string)
	if !ok {
		return nil
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}
