package store

import _ "embed"

//go:embed lazy_schema.sql
var lazySchemaSQL string

// EnsureLazyTables creates hosted_rooms* and delivery_obligations if missing.
// These are not part of first-run _init_schema; later subsystems create them
// on first use (D25).
func (db *DB) EnsureLazyTables() error {
	return execScript(db.SQL, lazySchemaSQL)
}

// HasTable reports whether a user table exists.
func (db *DB) HasTable(name string) (bool, error) {
	var n int
	err := db.SQL.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name = ?`, name).Scan(&n)
	return n > 0, err
}
