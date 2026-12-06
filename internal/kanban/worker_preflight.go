package kanban

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// ProfileConfigUnavailable is official ProfileConfigUnavailable.
type ProfileConfigUnavailable struct{ Msg string }

func (e ProfileConfigUnavailable) Error() string { return e.Msg }

// RefuseUnresolvedModel is official refuse_unresolved_model.
// Raises via returned error when the card would have no model; ProfileConfigUnavailable
// for infrastructure config outages. Missing profile dir is a no-op (worker refuses later).
func RefuseUnresolvedModel(task Task, workspace string, board string) error {
	assignee := ""
	if task.Assignee != nil {
		assignee = *task.Assignee
	}
	profile, err := home.NormalizeProfileName(assignee)
	if err != nil || profile == "" {
		profile = strings.TrimSpace(strings.ToLower(assignee))
	}
	profHome, err := home.ResolveProfileEnv(profile)
	if err != nil {
		// FileNotFoundError path: official returns without refusing.
		return nil
	}
	if task.ModelOverride != nil && strings.TrimSpace(*task.ModelOverride) != "" {
		return nil
	}
	cfgPath := filepath.Join(profHome, "config.yaml")
	cfg, err := config.Load(cfgPath)
	if err != nil {
		// Unreadable config: official logs and allows owner to decide.
		return nil
	}
	_, unresolved := taskModel(task, cfg)
	if !unresolved {
		return nil
	}
	msg := missingModelDetail(profile, profHome)
	if board != "" {
		msg = fmt.Sprintf("%s; then `hermes kanban --board %s unblock %s` if it was blocked", msg, board, task.ID)
	} else {
		msg = fmt.Sprintf("%s; then `hermes kanban unblock %s` if it was blocked", msg, task.ID)
	}
	_ = appendWorkerLogRefuse(task, board, msg)
	_ = workspace
	return fmt.Errorf("%s", msg)
}

func taskModel(task Task, cfg *pyval.Map) (model string, unresolved bool) {
	if task.ModelOverride != nil && strings.TrimSpace(*task.ModelOverride) != "" {
		return strings.TrimSpace(*task.ModelOverride), false
	}
	if cfg == nil {
		return "", true
	}
	raw, ok := cfg.Get("model")
	if ok {
		if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s), false
		}
		if m, ok := raw.(*pyval.Map); ok {
			for _, key := range []string{"default", "model"} {
				if v, ok := m.Get(key); ok {
					if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
						return strings.TrimSpace(s), false
					}
				}
			}
		}
	}
	// Fallback chain present → not unresolved (matches official get_fallback_chain gate).
	if hasFallbackChain(cfg) {
		return "", false
	}
	return "", true
}

func hasFallbackChain(cfg *pyval.Map) bool {
	if cfg == nil {
		return false
	}
	if v, ok := cfg.Get("fallback_providers"); ok && v != nil {
		switch t := v.(type) {
		case []any:
			return len(t) > 0
		default:
			// pyval.Map/List or other sequence: non-nil counts as configured.
			_ = t
			return true
		}
	}
	if v, ok := cfg.Get("fallback_model"); ok {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return true
		}
	}
	return false
}

func missingModelDetail(profile, profHome string) string {
	root := profHome
	if samePath(profHome, home.DefaultRoot()) {
		root = home.DefaultRoot()
	}
	return fmt.Sprintf(
		"No model configured for profile %s; pin one on this card with `hermes kanban set-model`, or run `hermes -p %s model` with HERMES_HOME=%s",
		profile, profile, root,
	)
}

func appendWorkerLogRefuse(task Task, board, message string) error {
	// Best-effort: write under board workspaces worker log if present.
	root := WorkspacesRoot(board)
	dir := filepath.Join(root, task.ID)
	_ = os.MkdirAll(dir, 0o755)
	path := filepath.Join(dir, "worker.log")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = fmt.Fprintf(f, "Kanban worker refused: %s\n", message)
	return err
}
