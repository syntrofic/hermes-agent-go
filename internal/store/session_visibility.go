package store

import "database/sql"

// SetSessionVisibility updates the full continuation lineage. Nil fields keep
// the stored values. An explicit archive choice clears auto-archive state.
func (db *DB) SetSessionVisibility(id string, archived, hidden *bool) ([]string, error) {
	var ids []string
	err := db.withWrite(func(tx *sql.Tx) error {
		for _, field := range []struct {
			key   string
			value *bool
		}{{"archived", archived}, {"hidden", hidden}} {
			if field.value == nil {
				continue
			}
			var err error
			ids, err = setLineageColumn(tx, field.key, id, *field.value)
			if err != nil {
				return err
			}
		}
		return nil
	})
	return ids, err
}
