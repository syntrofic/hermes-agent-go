package kanban

import (
	"database/sql"
	"fmt"
	"strings"
)

func validateModelOverride(model, provider *string) (*string, *string, error) {
	var m, p *string
	if model != nil {
		s := strings.TrimSpace(*model)
		if s != "" {
			m = &s
		}
	}
	if provider != nil {
		s := strings.TrimSpace(*provider)
		if s != "" {
			p = &s
		}
	}
	if p != nil && m == nil {
		return nil, nil, fmt.Errorf("provider_override requires a model_override")
	}
	return m, p, nil
}

// SetModelOverride is official set_model_override. ok=false means unknown task.
func SetModelOverride(db *sql.DB, taskID string, model, provider *string) (bool, error) {
	model, provider, err := validateModelOverride(model, provider)
	if err != nil {
		return false, err
	}
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	st, ok := taskStatus(tx, taskID)
	if !ok {
		return false, nil
	}
	if st == "archived" {
		return false, fmt.Errorf("cannot set model override on archived task %s", taskID)
	}
	if _, err := tx.Exec(`UPDATE tasks SET model_override = ?, provider_override = ? WHERE id = ?`,
		ptrStr(model), ptrStr(provider), taskID); err != nil {
		return false, err
	}
	if err := AppendEvent(tx, taskID, "model_override_set", map[string]any{
		"model": model, "provider": provider,
	}, nil); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
